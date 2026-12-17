package grpcserver

import (
	"context"
	"errors"

	"buf.build/go/protovalidate"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/assanoff/skit/errs"
)

// WithProtoValidate installs a unary interceptor that validates every request
// message against its buf.validate rules (protovalidate) before the handler
// runs. A violation is returned as errs.InvalidArgument with the invalid fields,
// which the built-in error-map interceptor turns into a gRPC InvalidArgument
// status with a google.rpc.BadRequest detail — so handlers need not re-check the
// constraints declared in the .proto.
//
// The validator is built once and is safe for concurrent use. If the CEL
// environment fails to build (a misconfiguration), the interceptor fails every
// request with Internal rather than silently skipping validation.
func WithProtoValidate() Option {
	v, err := protovalidate.New()
	return func(o *options) {
		o.unaryExtra = append(o.unaryExtra, validateUnary(v, err))
	}
}

func validateUnary(v protovalidate.Validator, buildErr error) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if buildErr != nil {
			return nil, errs.Newf(errs.Internal, "protovalidate: %s", buildErr)
		}
		if msg, ok := req.(proto.Message); ok {
			if err := v.Validate(msg); err != nil {
				return nil, violation(err)
			}
		}
		return handler(ctx, req)
	}
}

// violation is the error of a message err says is not valid, with its fields.
func violation(err error) *errs.Error {
	e := errs.New(errs.InvalidArgument, err)
	if verr, ok := errors.AsType[*protovalidate.ValidationError](err); ok {
		for _, v := range verr.Violations {
			e.Fields = append(e.Fields, errs.FieldError{
				Field: protovalidate.FieldPathString(v.Proto.GetField()),
				Error: v.Proto.GetMessage(),
			})
		}
	}
	return e
}
