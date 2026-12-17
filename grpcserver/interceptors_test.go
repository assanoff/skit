package grpcserver

import (
	"context"
	"testing"
	"time"

	"github.com/matryer/is"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRecoveryUnaryConvertsPanic(t *testing.T) {
	is := is.New(t)

	interceptor := recoveryUnary(nil) // a nil logger must be safe
	handler := func(ctx context.Context, req any) (any, error) {
		panic("boom")
	}

	resp, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/svc/M"}, handler)

	is.True(resp == nil)
	st, ok := status.FromError(err)
	is.True(ok)
	is.Equal(st.Code(), codes.Internal) // a panic becomes Internal, not a crash
}

// The log line of an RPC names its fields as the RPC semantic conventions do.
func TestRPCLogArgs(t *testing.T) {
	is := is.New(t)

	args := rpcLogArgs("/test.Echo/Ping", status.Error(codes.NotFound, "no widget"), 1500*time.Millisecond)

	is.Equal(args, []any{
		"rpc.method", "test.Echo/Ping",
		"rpc.response.status_code", "NOT_FOUND",
		"rpc.server.call.duration", 1.5,
	})
}
