package httpserver

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func TestNewAppliesDefaults(t *testing.T) {
	s := New(Config{Addr: ":0"}, http.NewServeMux())
	if s.Name() != defaultName {
		t.Fatalf("name = %q, want %q", s.Name(), defaultName)
	}
	if s.Addr() != ":0" {
		t.Fatalf("addr = %q", s.Addr())
	}
	if s.shutdownTimeout != defaultShutdownTimeout {
		t.Fatalf("shutdownTimeout = %s, want %s", s.shutdownTimeout, defaultShutdownTimeout)
	}
	if s.server.ReadHeaderTimeout != defaultReadHeader {
		t.Fatalf("readHeaderTimeout = %s, want %s", s.server.ReadHeaderTimeout, defaultReadHeader)
	}
	if s.server.IdleTimeout != defaultIdleTimeout {
		t.Fatalf("idleTimeout = %s, want %s", s.server.IdleTimeout, defaultIdleTimeout)
	}
}

func TestNewCustomNameAndDisabledReadHeader(t *testing.T) {
	s := New(Config{Name: "status-server", ReadHeaderTimeout: -1}, http.NewServeMux())
	if s.Name() != "status-server" {
		t.Fatalf("name = %q", s.Name())
	}
	if s.server.ReadHeaderTimeout != 0 {
		t.Fatalf("readHeaderTimeout = %s, want 0 (disabled)", s.server.ReadHeaderTimeout)
	}
}

func TestNewNegativeIdleTimeoutLeavesItToNetHTTP(t *testing.T) {
	s := New(Config{IdleTimeout: -1}, http.NewServeMux())
	if s.server.IdleTimeout != 0 {
		t.Fatalf("idleTimeout = %s, want 0 (net/http default)", s.server.IdleTimeout)
	}
}

func TestServeAndGracefulStop(t *testing.T) {
	lis, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	s := New(Config{Name: "test", Logger: quietLogger()}, http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		},
	))

	errCh := make(chan error, 1)
	go func() { errCh <- s.Serve(lis) }()

	resp, err := http.Get("http://" + lis.Addr().String() + "/")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusTeapot)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("serve returned error: %v", err)
	}
}

// Start reports an address it cannot bind instead of serving.
func TestStartAddrInUse(t *testing.T) {
	lis, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = lis.Close() })

	s := New(Config{Addr: lis.Addr().String(), Logger: quietLogger()}, http.NotFoundHandler())

	errCh := make(chan error, 1)
	go func() { errCh <- s.Start(context.Background()) }()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("Start on an address in use = nil, want an error")
		}
	case <-time.After(5 * time.Second):
		_ = s.Stop(context.Background())
		t.Fatal("Start is serving on an address in use")
	}
}

// A handler still running when the shutdown wait runs out does not keep the
// server alive: Stop reports the timeout and closes its connection.
func TestStopClosesStuckConnections(t *testing.T) {
	lis, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	entered, released := make(chan struct{}), make(chan struct{})
	s := New(Config{Logger: quietLogger()}, http.HandlerFunc(
		func(_ http.ResponseWriter, r *http.Request) {
			close(entered)
			<-r.Context().Done() // canceled once the connection is closed
			close(released)
		},
	))
	go func() { _ = s.Serve(lis) }()
	go func() {
		resp, err := http.Get("http://" + lis.Addr().String() + "/")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := s.Stop(ctx); err == nil {
		t.Fatal("Stop with a stuck handler = nil, want the shutdown timeout")
	}

	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("the stuck connection was not closed")
	}
}

// The Server func sees the server with the fields of Config already set, and
// what it sets stays.
func TestServerFuncRunsLast(t *testing.T) {
	var readHeader time.Duration
	s := New(Config{Server: func(srv *http.Server) {
		readHeader = srv.ReadHeaderTimeout
		srv.MaxHeaderBytes = 1 << 10
	}}, http.NewServeMux())
	if readHeader != defaultReadHeader {
		t.Fatalf("the func saw readHeaderTimeout %s, want the default %s", readHeader, defaultReadHeader)
	}
	if s.server.MaxHeaderBytes != 1<<10 {
		t.Fatalf("maxHeaderBytes = %d, want what the func set", s.server.MaxHeaderBytes)
	}
}

// A server given a TLSConfig serves HTTPS with HTTP/2, on Start and on Serve.
func TestServesTLS(t *testing.T) {
	cert, roots := testCert(t)
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{RootCAs: roots},
		ForceAttemptHTTP2: true,
	}}
	runs := map[string]func(*Server) error{
		"Start": func(s *Server) error {
			return s.Start(context.Background())
		},
		"Serve": func(s *Server) error {
			lis, err := net.Listen("tcp", s.Addr())
			if err != nil {
				return err
			}
			return s.Serve(lis)
		},
	}
	for name, run := range runs {
		t.Run(name, func(t *testing.T) {
			ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
			s := New(Config{Addr: freeAddr(t), Logger: quietLogger(), Server: func(srv *http.Server) {
				srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
			}}, ok)
			done := make(chan error, 1)
			go func() { done <- run(s) }()

			getTLS(t, client, s.Addr())
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := s.Stop(ctx); err != nil {
				t.Fatalf("stop: %v", err)
			}
			if err := <-done; err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		})
	}
}

// A plain server serves more than one listener: net/http fills in its
// TLSConfig on the first Serve, and that does not turn the next one into TLS.
func TestPlainServesTwoListeners(t *testing.T) {
	s := New(Config{Logger: quietLogger()}, http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		},
	))
	client := &http.Client{Timeout: 2 * time.Second}
	errs := make(chan error, 2)
	for range 2 {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		go func() { errs <- s.Serve(lis) }()
		resp, err := client.Get("http://" + lis.Addr().String() + "/")
		if err != nil {
			t.Fatalf("get: %v (serve: %v)", err, receive(errs))
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusTeapot {
			t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusTeapot)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("serve: %v", err)
		}
	}
}

// receive returns what errs holds now, or nil.
func receive(errs chan error) error {
	select {
	case err := <-errs:
		return err
	default:
		return nil
	}
}

// getTLS asks the server on addr over HTTPS, waiting for it to listen, and
// fails unless the answer is 200 over HTTP/2.
func getTLS(t *testing.T, client *http.Client, addr string) {
	t.Helper()
	var err error
	for range 100 {
		var resp *http.Response
		resp, err = client.Get("https://" + addr + "/")
		if err != nil {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ProtoMajor != 2 {
			t.Fatalf("status %d over %s, want 200 over HTTP/2", resp.StatusCode, resp.Proto)
		}
		return
	}
	t.Fatalf("get https://%s: %v", addr, err)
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
