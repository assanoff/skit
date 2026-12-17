package grpcserver

import (
	"context"
	"log/slog"
	"strings"

	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/assanoff/skit/errs"
	skotel "github.com/assanoff/skit/otel"
)

// errorMapper turns the errors of the handlers into gRPC statuses as its policy
// says, the counterpart of mid.Errors of the REST stack.
type errorMapper struct {
	policy errs.Policy
	log    *slog.Logger
}

// unary maps the error of a unary RPC.
func (m errorMapper) unary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		resp, err := handler(ctx, req)
		if err == nil {
			return resp, nil
		}
		return resp, m.toStatus(ctx, info.FullMethod, err)
	}
}

// stream maps the error of a stream RPC.
func (m errorMapper) stream() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if err := handler(srv, ss); err != nil {
			return m.toStatus(ss.Context(), info.FullMethod, err)
		}
		return nil
	}
}

// toStatus maps the error of an RPC of fullMethod to a gRPC status error and
// records a server fault. An error that is a status already keeps its code and
// details, and its message unless it is a server fault: that one is hidden as
// any other.
func (m errorMapper) toStatus(ctx context.Context, fullMethod string, err error) error {
	st, ready := status.FromError(err)
	if ready {
		e := errs.Newf(errs.Code(st.Code()), "%s", st.Message())
		if !e.ServerFault() {
			return err
		}
		m.record(ctx, fullMethod, e, err)
		p := st.Proto()
		p.Message = errs.Sanitize(m.policy.Public(ctx, e).Message)
		return status.FromProto(p).Err()
	}

	e := m.policy.From(ctx, err)
	if e.ServerFault() {
		m.record(ctx, fullMethod, e, err)
	}
	return newStatus(m.policy.Public(ctx, e)).Err()
}

// record marks the span of the RPC failed, with the code of e as error.type,
// and logs err, the error the handler returned.
func (m errorMapper) record(ctx context.Context, fullMethod string, e *errs.Error, err error) {
	// otelgrpc replaces the status description with the message of the status.
	skotel.SetError(trace.SpanFromContext(ctx), e)
	if m.log != nil {
		m.log.ErrorContext(ctx, "request failed",
			string(semconv.RPCMethodKey), strings.TrimPrefix(fullMethod, "/"),
			"code", e.CodeStr, "err", err)
	}
}

// newStatus is the status of e: errs.Code values are aligned with the gRPC
// codes, so the code is a direct cast. The invalid fields go as a
// google.rpc.BadRequest detail.
func newStatus(e *errs.Error) *status.Status {
	st := status.New(codes.Code(e.Code), errs.Sanitize(e.Message))
	if len(e.Fields) == 0 {
		return st
	}
	bad := &errdetails.BadRequest{}
	for _, f := range e.Fields {
		bad.FieldViolations = append(bad.FieldViolations,
			&errdetails.BadRequest_FieldViolation{Field: f.Field, Description: f.Error})
	}
	detailed, err := st.WithDetails(bad)
	if err != nil { // no details on an OK status
		return st
	}
	return detailed
}
