package grpcvalidate

import (
	"context"
	"errors"
	"strings"
	"testing"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"github.com/matryer/is"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/assanoff/skit/errs"
	"github.com/assanoff/skit/grpcserver"
	"github.com/assanoff/skit/grpctest"
)

// A request that breaks a buf.validate rule of its message never reaches the
// handler and ends with InvalidArgument; a valid one passes.
func TestUnary(t *testing.T) {
	is := is.New(t)
	widget := widgetDescriptor(t)
	var handled int
	conn := grpctest.New(t, grpcserver.Config{},
		[]grpcserver.Service{widgets{msg: widget, handled: &handled}},
		grpcserver.WithUnaryInterceptors(Unary())).Conn

	create := func(name string) error {
		req := dynamicpb.NewMessage(widget)
		req.Set(widget.Fields().ByName("name"), protoreflect.ValueOfString(name))
		return conn.Invoke(t.Context(), "/test.Widgets/Create", req, dynamicpb.NewMessage(widget))
	}
	is.Equal(status.Code(create("")), codes.InvalidArgument) // min_len 1
	is.Equal(handled, 0)                                     // the handler did not run
	is.NoErr(create("gear"))
	is.Equal(handled, 1)
}

// widgetDescriptor describes the message test.Widget with one field,
// string name = 1 [(buf.validate.field).string.min_len = 1], built here
// instead of generated from a .proto.
func widgetDescriptor(t *testing.T) protoreflect.MessageDescriptor {
	t.Helper()
	opts := &descriptorpb.FieldOptions{}
	proto.SetExtension(opts, validate.E_Field, &validate.FieldRules{
		Type: &validate.FieldRules_String_{
			String_: &validate.StringRules{MinLen: new(uint64(1))},
		},
	})
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:    new("test/widget.proto"),
		Package: new("test"),
		Syntax:  new("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: new("Widget"),
			Field: []*descriptorpb.FieldDescriptorProto{{
				Name:     new("name"),
				JsonName: new("name"),
				Number:   new(int32(1)),
				Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
				Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
				Options:  opts,
			}},
		}},
	}, nil)
	if err != nil {
		t.Fatalf("build descriptor: %v", err)
	}
	return file.Messages().Get(0)
}

// widgets is the service test.Widgets with the unary method Create, which
// takes and returns a test.Widget and counts its calls in handled.
type widgets struct {
	msg     protoreflect.MessageDescriptor
	handled *int
}

func (w widgets) Register(reg grpc.ServiceRegistrar) {
	create := func(srv any, ctx context.Context, dec func(any) error, in grpc.UnaryServerInterceptor) (any, error) {
		req := dynamicpb.NewMessage(w.msg)
		if err := dec(req); err != nil {
			return nil, err
		}
		call := func(_ context.Context, req any) (any, error) {
			*w.handled++
			return req, nil
		}
		info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/test.Widgets/Create"}
		return in(ctx, req, info, call)
	}
	reg.RegisterService(&grpc.ServiceDesc{
		ServiceName: "test.Widgets",
		HandlerType: (*any)(nil),
		Methods:     []grpc.MethodDesc{{MethodName: "Create", Handler: create}},
	}, w)
}

// A violation keeps the text of protovalidate and lists the invalid fields.
func TestUnaryReportsFields(t *testing.T) {
	is := is.New(t)
	called := false
	_, err := Unary()(t.Context(), dynamicpb.NewMessage(widgetDescriptor(t)),
		&grpc.UnaryServerInfo{}, passHandler(&called))

	is.True(!called)
	e, ok := errors.AsType[*errs.Error](err)
	is.True(ok)
	is.Equal(e.Code, errs.InvalidArgument)
	is.Equal(e.Fields, errs.FieldErrors{{Field: "name", Error: "must be at least 1 characters"}})
	is.True(strings.Contains(e.Message, "name: must be at least 1 characters"))
}

// A request that is not a proto message cannot be validated and is not blocked.
func TestUnaryPassesNonProtoRequest(t *testing.T) {
	is := is.New(t)
	called := false
	_, err := Unary()(t.Context(), "not a proto", &grpc.UnaryServerInfo{}, passHandler(&called))
	is.NoErr(err)
	is.True(called)
}

// A validator that failed to build fails every request with Internal rather
// than let it pass unchecked.
func TestUnaryReportsBuildError(t *testing.T) {
	is := is.New(t)
	called := false
	_, err := validateUnary(nil, errors.New("boom"))(t.Context(), "req",
		&grpc.UnaryServerInfo{}, passHandler(&called))
	is.True(!called)
	e, ok := errors.AsType[*errs.Error](err)
	is.True(ok)
	is.Equal(e.Code, errs.Internal)
}

// passHandler records that it ran.
func passHandler(called *bool) grpc.UnaryHandler {
	return func(_ context.Context, req any) (any, error) {
		*called = true
		return req, nil
	}
}
