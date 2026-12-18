package httpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"time"
)

const (
	defaultName            = "http-server"
	defaultReadHeader      = 5 * time.Second
	defaultIdleTimeout     = 30 * time.Second
	defaultShutdownTimeout = 10 * time.Second
)

// Config configures a Server. Only Addr is required; every other field falls
// back to a safe default.
type Config struct {
	// Addr is the listen address, e.g. ":8080".
	Addr string
	// Name identifies the server to the supervisor and in logs (default
	// "http-server"). Set it so REST/gateway/status read distinctly.
	Name string
	// ReadHeaderTimeout bounds reading request headers (default 5s) to guard
	// against Slowloris-style stalls. Set a negative duration to disable it.
	ReadHeaderTimeout time.Duration
	// IdleTimeout bounds how long a keep-alive connection waits for its next
	// request (default 30s). Set a negative duration to leave it to net/http,
	// which then uses ReadTimeout, or no limit when that is zero too.
	IdleTimeout time.Duration
	// ReadTimeout and WriteTimeout map to the http.Server fields of the same
	// name; zero leaves each at the net/http default (no limit).
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	// ShutdownTimeout bounds graceful shutdown when Stop's context carries no
	// deadline (default 10s).
	ShutdownTimeout time.Duration
	// Logger receives start/stop lines; defaults to slog.Default().
	Logger *slog.Logger
	// ErrorLog receives net/http's own errors — failed TLS handshakes, a
	// superfluous WriteHeader, a panic net/http recovered; nil uses the standard
	// logger. To keep them in the service log, pass
	// slog.NewLogLogger(logger.Handler(), slog.LevelError).
	ErrorLog *log.Logger
	// Server, when set, is called with the *http.Server New builds, after the
	// fields above are applied, so what it sets wins: MaxHeaderBytes,
	// Protocols, ConnContext and the like. A TLSConfig set here makes the
	// server serve HTTPS (see the package doc, TLS).
	Server func(*http.Server)
}

// Server serves an http.Handler on its own listener and implements
// worker.Runnable (Start/Stop/Name). It is the standard-library-idiomatic core
// of the server kit: REST, the gRPC-gateway and the status server are all just
// this brick wrapped around a different http.Handler, so they compose in a
// single worker.Group.
type Server struct {
	server          *http.Server
	log             *slog.Logger
	name            string
	shutdownTimeout time.Duration
	// tls is whether the server serves HTTPS, decided in New: net/http fills
	// in TLSConfig on a plain Serve, so it does not tell later.
	tls bool
}

// New wraps h in an *http.Server configured by cfg. The server is not listening
// until Start (or Serve) is called.
func New(cfg Config, h http.Handler) *Server {
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           h,
		ReadHeaderTimeout: timeout(cfg.ReadHeaderTimeout, defaultReadHeader),
		IdleTimeout:       timeout(cfg.IdleTimeout, defaultIdleTimeout),
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		ErrorLog:          cfg.ErrorLog,
	}
	if cfg.Server != nil {
		cfg.Server(srv)
	}
	return &Server{
		server:          srv,
		log:             cmp.Or(cfg.Logger, slog.Default()),
		name:            cmp.Or(cfg.Name, defaultName),
		shutdownTimeout: cmp.Or(cfg.ShutdownTimeout, defaultShutdownTimeout),
		tls:             srv.TLSConfig != nil,
	}
}

// timeout resolves a timeout whose zero value means def and whose negative
// value means none.
func timeout(d, def time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	return cmp.Or(d, def)
}

// Name identifies the runnable to the supervisor.
func (s *Server) Name() string { return s.name }

// Addr returns the configured listen address.
func (s *Server) Addr() string { return s.server.Addr }

// Handler returns what the server serves, so a test can drive it through
// httptest without a listener.
func (s *Server) Handler() http.Handler { return s.server.Handler }

// Start binds a listener on the configured address and serves until Stop,
// over TLS when Config.Server gave the server a TLSConfig.
// ErrServerClosed is treated as a clean shutdown.
func (s *Server) Start(ctx context.Context) error {
	s.log.InfoContext(ctx, "http server listening",
		"name", s.name, "addr", s.server.Addr, "tls", s.tls)
	if s.tls {
		return s.served("listen and serve", s.server.ListenAndServeTLS("", ""))
	}
	return s.served("listen and serve", s.server.ListenAndServe())
}

// Serve serves on the provided listener until Stop, over TLS when Config.Server
// gave the server a TLSConfig. It is useful for tests (an ephemeral localhost:0 listener)
// and for callers that manage their own listener. ErrServerClosed is treated as
// a clean shutdown.
func (s *Server) Serve(lis net.Listener) error {
	if s.tls {
		return s.served("serve", s.server.ServeTLS(lis, "", ""))
	}
	return s.served("serve", s.server.Serve(lis))
}

// served wraps the error of a serving method of http.Server with op;
// ErrServerClosed, a clean shutdown, is nil.
func (s *Server) served(op string, err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("%s: %s: %w", s.name, op, err)
}

// Stop gracefully drains in-flight requests, bounding the wait by
// ShutdownTimeout when ctx carries no deadline. Connections still busy when the
// wait runs out are closed, so a stuck handler cannot keep the server alive.
func (s *Server) Stop(ctx context.Context) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), s.shutdownTimeout)
		defer cancel()
	}
	s.log.InfoContext(ctx, "http server shutting down", "name", s.name)
	if err := s.server.Shutdown(ctx); err != nil {
		_ = s.server.Close()
		return fmt.Errorf("%s: graceful shutdown: %w", s.name, err)
	}
	return nil
}
