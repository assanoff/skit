package grpcserver_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"log/slog"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/matryer/is"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/assanoff/skit/grpcserver"
)

func TestServerIdentity(t *testing.T) {
	is := is.New(t)
	srv := grpcserver.New(slog.New(slog.DiscardHandler), grpcserver.Config{Addr: ":9090"})

	is.Equal(srv.Name(), "grpc-server")
	is.Equal(srv.Addr(), ":9090") // the configured address, not the bound one

	named := grpcserver.New(slog.New(slog.DiscardHandler), grpcserver.Config{Name: "grpc-admin"})
	is.Equal(named.Name(), "grpc-admin")
}

// A service registered on ServiceRegistrar is served like one from Install.
func TestServiceRegistrar(t *testing.T) {
	is := is.New(t)
	srv := grpcserver.New(slog.New(slog.DiscardHandler), grpcserver.Config{})
	outcomes{}.Register(srv.ServiceRegistrar())
	conn := dial(t, srv)

	err := conn.Invoke(t.Context(), "/test.Outcomes/Ok", &emptypb.Empty{}, &emptypb.Empty{})
	is.NoErr(err)
}

// Start serves until Stop, over TLS when ServerOptions give TLS credentials.
func TestStartServesUntilStop(t *testing.T) {
	cert, roots := testCert(t)
	serverTLS := credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}})
	cases := []struct {
		name   string
		opts   []grpc.ServerOption
		client credentials.TransportCredentials
	}{
		{"insecure", nil, insecure.NewCredentials()},
		{"tls", []grpc.ServerOption{grpc.Creds(serverTLS)}, credentials.NewTLS(&tls.Config{RootCAs: roots})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			is := is.New(t)
			addr := freeAddr(t)
			srv := grpcserver.New(slog.New(slog.DiscardHandler),
				grpcserver.Config{Addr: addr, ServerOptions: c.opts})
			done := make(chan error, 1)
			go func() { done <- srv.Start(context.Background()) }()

			conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(c.client))
			is.NoErr(err)
			defer func() { _ = conn.Close() }()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			resp, err := healthpb.NewHealthClient(conn).
				Check(ctx, &healthpb.HealthCheckRequest{}, grpc.WaitForReady(true))
			is.NoErr(err)
			is.Equal(resp.GetStatus(), healthpb.HealthCheckResponse_SERVING)

			is.NoErr(srv.Stop(context.Background()))
			is.NoErr(<-done) // Start returns nil once stopped
		})
	}
}

func TestStartFailsOnBusyAddr(t *testing.T) {
	is := is.New(t)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	is.NoErr(err)
	defer func() { _ = lis.Close() }()
	srv := grpcserver.New(slog.New(slog.DiscardHandler),
		grpcserver.Config{Addr: lis.Addr().String()})

	err = srv.Start(context.Background())
	is.True(err != nil)
	is.True(strings.Contains(err.Error(), "listen")) // the bind failed
}

// ServerOptions come after the options the server builds from Config, so where
// both set one thing, they win.
func TestServerOptionsWin(t *testing.T) {
	is := is.New(t)
	srv := grpcserver.New(slog.New(slog.DiscardHandler), grpcserver.Config{
		MaxRecvMsgSize: 1 << 20,
		ServerOptions:  []grpc.ServerOption{grpc.MaxRecvMsgSize(16)},
	})
	health := healthpb.NewHealthClient(dial(t, srv))

	_, err := health.Check(t.Context(), &healthpb.HealthCheckRequest{})
	is.NoErr(err) // an empty request fits in 16 bytes
	long := &healthpb.HealthCheckRequest{Service: strings.Repeat("s", 64)}
	_, err = health.Check(t.Context(), long)
	is.Equal(status.Code(err), codes.ResourceExhausted)
}

// testCert returns a certificate for 127.0.0.1 and the pool that trusts it.
func testCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	ts.StartTLS()
	defer ts.Close()
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	return ts.TLS.Certificates[0], roots
}

// freeAddr returns a loopback address with a port free a moment ago.
func freeAddr(t *testing.T) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := lis.Addr().String()
	_ = lis.Close()
	return addr
}
