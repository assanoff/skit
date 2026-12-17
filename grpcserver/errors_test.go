package grpcserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/matryer/is"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/assanoff/skit/errs"
)

// mapError returns the status m makes of the error of a handler, and what it
// logs.
func mapError(t *testing.T, policy errs.Policy, err error) (st *status.Status, logged string) {
	t.Helper()
	var buf bytes.Buffer
	m := errorMapper{policy: policy, log: slog.New(slog.NewTextHandler(&buf, nil))}
	_, got := m.unary()(t.Context(), nil, &grpc.UnaryServerInfo{FullMethod: "/test.Echo/Ping"},
		func(context.Context, any) (any, error) { return nil, err })
	streamed := m.stream()(nil, &fakeStream{ctx: t.Context()}, &grpc.StreamServerInfo{FullMethod: "/test.Echo/Ping"},
		func(any, grpc.ServerStream) error { return err })
	st, ok := status.FromError(got)
	if !ok {
		t.Fatalf("not a status: %v", got)
	}
	if st.String() != status.Convert(streamed).String() {
		t.Errorf("stream maps to %v, unary to %v", streamed, got)
	}
	line, _, _ := strings.Cut(buf.String(), "\n")
	return st, line
}

// A server fault reaches the client without its message, and the log has the
// cause, whatever the handler returned: a plain error, an *errs.Error or a
// status of its own or of another service.
func TestServerFaultIsHiddenAndLogged(t *testing.T) {
	db := errors.New("pq host=10.0.0.5")
	for name, tc := range map[string]struct {
		err  error
		code codes.Code
	}{
		"plain":      {fmt.Errorf("load widget: %w", db), codes.Internal},
		"errs":       {errs.Wrapf(errs.Unavailable, db, "load widget"), codes.Unavailable},
		"status":     {status.Error(codes.DataLoss, "pq host=10.0.0.5"), codes.DataLoss},
		"downstream": {fmt.Errorf("call: %w", status.Error(codes.Unavailable, "dial host=10.0.0.5")), codes.Unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			is := is.New(t)
			st, logged := mapError(t, errs.Policy{}, tc.err)
			is.Equal(st.Code(), tc.code)
			is.Equal(st.Message(), "internal server error")
			is.True(strings.Contains(logged, `level=ERROR msg="request failed" rpc.method=test.Echo/Ping`))
			is.True(strings.Contains(logged, "host=10.0.0.5"))

			st, _ = mapError(t, errs.Policy{ShowInternal: true}, tc.err)
			is.Equal(st.Code(), tc.code)
			is.True(strings.Contains(st.Message(), "host=10.0.0.5"))
		})
	}
}

// An error of the client reaches it as it is and is not logged: an *errs.Error,
// a status, and the end of the request by the client.
func TestClientErrorPasses(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		code    codes.Code
		message string
	}{
		"errs":     {errs.Newf(errs.NotFound, "widget 7"), codes.NotFound, "widget 7"},
		"secret":   {errs.Newf(errs.InvalidArgument, "token=abc"), codes.InvalidArgument, "token=***"},
		"status":   {status.Error(codes.PermissionDenied, "nope"), codes.PermissionDenied, "nope"},
		"canceled": {fmt.Errorf("query: %w", context.Canceled), codes.Canceled, "query: context canceled"},
	} {
		t.Run(name, func(t *testing.T) {
			is := is.New(t)
			st, logged := mapError(t, errs.Policy{}, tc.err)
			is.Equal(st.Code(), tc.code)
			is.Equal(st.Message(), tc.message)
			is.Equal(logged, "")
		})
	}
	is.New(t).NoErr(func() error {
		_, err := errorMapper{}.unary()(t.Context(), nil, &grpc.UnaryServerInfo{},
			func(context.Context, any) (any, error) { return "v", nil })
		return err
	}())
}

// The invalid fields go as a google.rpc.BadRequest detail.
func TestFieldsAreDetails(t *testing.T) {
	is := is.New(t)
	var fe errs.FieldErrors
	fe.Add("name", errors.New("required"))
	fe.Add("items[1].count", errors.New("gt"))

	st, _ := mapError(t, errs.Policy{}, fe.Err())
	is.Equal(st.Code(), codes.InvalidArgument)
	is.Equal(len(st.Details()), 1)
	bad, ok := st.Details()[0].(*errdetails.BadRequest)
	is.True(ok)
	is.Equal(len(bad.GetFieldViolations()), 2)
	is.Equal(bad.GetFieldViolations()[1].GetField(), "items[1].count")
	is.Equal(bad.GetFieldViolations()[1].GetDescription(), "gt")
}

// A status of a server fault loses its message only: a client needs the
// details, such as when to retry.
func TestStatusKeepsDetails(t *testing.T) {
	is := is.New(t)
	busy, err := status.New(codes.Unavailable, "pool of 10.0.0.5 is full").
		WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(1)})
	is.NoErr(err)

	st, _ := mapError(t, errs.Policy{}, busy.Err())
	is.Equal(st.Message(), "internal server error")
	is.Equal(len(st.Details()), 1)
}

// The policy works as in the REST chain: Convert gives an error of the service
// its code, and Translate gets what the client may see.
func TestPolicy(t *testing.T) {
	is := is.New(t)
	errNoMoney := errors.New("no money")
	policy := errs.Policy{
		Convert: func(_ context.Context, err error) *errs.Error {
			if errors.Is(err, errNoMoney) {
				return errs.New(errs.FailedPrecondition, err)
			}
			return nil
		},
		Translate: func(_ context.Context, e *errs.Error) *errs.Error {
			out := *e
			out.Message = "ru: " + e.Message
			return &out
		},
	}

	st, _ := mapError(t, policy, fmt.Errorf("pay: %w", errNoMoney))
	is.Equal(st.Code(), codes.FailedPrecondition)
	is.Equal(st.Message(), "ru: pay: no money")
	st, _ = mapError(t, policy, errors.New("pq"))
	is.Equal(st.Message(), "ru: internal server error")
	st, _ = mapError(t, policy, status.Error(codes.Internal, "pq"))
	is.Equal(st.Message(), "ru: internal server error")
}

// A server fault marks the span of the RPC with its code; an error of the
// client leaves it alone.
func TestErrorMarksSpan(t *testing.T) {
	is := is.New(t)
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	for _, err := range []error{errors.New("pq"), errs.Newf(errs.NotFound, "x")} {
		ctx, span := tp.Tracer("test").Start(t.Context(), "test.Echo/Ping")
		_ = errorMapper{}.toStatus(ctx, "/test.Echo/Ping", err)
		span.End()
	}

	fault := attribute.NewSet(rec.Ended()[0].Attributes()...)
	errType, _ := fault.Value(semconv.ErrorTypeKey)
	is.Equal(errType.AsString(), "internal")
	is.Equal(len(rec.Ended()[1].Attributes()), 0)
}
