package grpcserver

import (
	"context"
	"errors"
	"strings"
	"testing"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"buf.build/go/protovalidate"
	"github.com/matryer/is"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/assanoff/skit/errs"
)

// passHandler records that it ran and returns a sentinel response.
func passHandler(called *bool) grpc.UnaryHandler {
	return func(_ context.Context, _ any) (any, error) {
		*called = true
		return "ok", nil
	}
}

func TestValidateUnaryPassesValidMessage(t *testing.T) {
	v, err := protovalidate.New()
	if err != nil {
		t.Fatalf("protovalidate.New: %v", err)
	}
	in := validateUnary(v, nil)

	called := false
	// emptypb.Empty carries no buf.validate rules, so validation succeeds and the
	// handler runs.
	resp, err := in(context.Background(), &emptypb.Empty{}, &grpc.UnaryServerInfo{}, passHandler(&called))
	if err != nil {
		t.Fatalf("interceptor returned error: %v", err)
	}
	if !called {
		t.Fatal("handler was not called for a valid message")
	}
	if resp != "ok" {
		t.Fatalf("resp = %v, want ok", resp)
	}
}

func TestValidateUnaryPassesNonProtoRequest(t *testing.T) {
	v, err := protovalidate.New()
	if err != nil {
		t.Fatalf("protovalidate.New: %v", err)
	}
	in := validateUnary(v, nil)

	called := false
	// A non-proto request cannot be validated; the interceptor must not block it.
	if _, err := in(context.Background(), "not a proto", &grpc.UnaryServerInfo{}, passHandler(&called)); err != nil {
		t.Fatalf("interceptor returned error: %v", err)
	}
	if !called {
		t.Fatal("handler was not called for a non-proto request")
	}
}

func TestValidateUnaryReportsBuildError(t *testing.T) {
	in := validateUnary(nil, errors.New("boom"))

	called := false
	_, err := in(context.Background(), &emptypb.Empty{}, &grpc.UnaryServerInfo{}, passHandler(&called))
	if err == nil {
		t.Fatal("expected an error when the validator failed to build")
	}
	if called {
		t.Fatal("handler must not run when the validator is unavailable")
	}
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.Internal {
		t.Fatalf("want errs.Internal, got %v", err)
	}
}

// A violation keeps the text of protovalidate and lists the invalid fields.
func TestValidateUnaryReportsFields(t *testing.T) {
	is := is.New(t)
	v, err := protovalidate.New()
	is.NoErr(err)

	called := false
	_, err = validateUnary(v, nil)(t.Context(), widgetWithoutName(t), &grpc.UnaryServerInfo{}, passHandler(&called))
	is.True(!called)
	e, ok := errors.AsType[*errs.Error](err)
	is.True(ok)
	is.Equal(e.Code, errs.InvalidArgument)
	is.Equal(e.Fields, errs.FieldErrors{{Field: "name", Error: "must be at least 1 characters"}})
	is.True(strings.Contains(e.Message, "name: must be at least 1 characters"))
}

// widgetWithoutName is an empty message of the type
//
//	message Widget { string name = 1 [(buf.validate.field).string.min_len = 1]; }
func widgetWithoutName(t *testing.T) proto.Message {
	t.Helper()
	opts := &descriptorpb.FieldOptions{}
	proto.SetExtension(opts, validate.E_Field, validate.FieldRules_builder{
		String: validate.StringRules_builder{MinLen: new(uint64(1))}.Build(),
	}.Build())
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:       new("widget.proto"),
		Package:    new("test"),
		Syntax:     new("proto3"),
		Dependency: []string{"buf/validate/validate.proto"},
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: new("Widget"),
			Field: []*descriptorpb.FieldDescriptorProto{{
				Name:     new("name"),
				JsonName: new("name"),
				Number:   new(int32(1)),
				Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
				Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
				Options:  opts,
			}},
		}},
	}, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatalf("build widget.proto: %v", err)
	}
	return dynamicpb.NewMessage(file.Messages().Get(0))
}
