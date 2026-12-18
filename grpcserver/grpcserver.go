package grpcserver

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"

	"github.com/assanoff/skit/errs"
)

// defaultName is the name of a server whose Config gives none.
const defaultName = "grpc-server"

// Config configures the gRPC server.
type Config struct {
	// Addr is the listen address, e.g. ":9090".
	Addr string
	// Name identifies the server to the supervisor and in logs (default
	// "grpc-server"). Set it when one process runs more than one.
	Name string
	// ShutdownTimeout bounds graceful shutdown before a hard stop (default 10s).
	ShutdownTimeout time.Duration
	// EnableReflection turns on server reflection (handy for grpcurl in dev).
	EnableReflection bool
	// Errors is how the server answers with errors: their codes, translation and
	// what a client sees of a server fault. The zero value hides the messages of
	// server faults. Give mid.Config of the REST chain the same value.
	Errors errs.Policy
	// Metrics is the registry of the RPC metrics (skit_grpc_server_*); nil
	// disables them.
	Metrics prometheus.Registerer
	// TracerProvider records a server span per RPC (otelgrpc); nil → the global
	// provider.
	TracerProvider trace.TracerProvider

	// --- performance / tuning ---

	// MaxRecvMsgSize / MaxSendMsgSize override the 4 MiB defaults (bytes).
	MaxRecvMsgSize int
	MaxSendMsgSize int
	// NumStreamWorkers bounds the pool of goroutines serving streams; 0 spawns
	// one goroutine per stream (the gRPC default).
	NumStreamWorkers uint32
	// Keepalive tunes connection liveness; zero values fall back to gRPC defaults.
	Keepalive KeepaliveConfig

	// ServerOptions are passed to grpc.NewServer after the options New builds
	// from the fields above. An option that sets one value wins over its field:
	// TLS (grpc.Creds), MaxRecvMsgSize, MaxConcurrentStreams, a codec. One that
	// adds keeps the built-in ones: grpc.StatsHandler runs beside the span
	// handler, grpc.ChainUnaryInterceptor lands after WithUnaryInterceptors,
	// closest to the handler. Give interceptors to WithUnaryInterceptors and
	// WithStreamInterceptors: one given here as grpc.UnaryInterceptor or
	// grpc.StreamInterceptor runs first, outside the recovery, metrics and
	// error mapping of the built-in chain.
	ServerOptions []grpc.ServerOption
}

// KeepaliveConfig mirrors the gRPC keepalive server parameters and enforcement
// policy. Zero values are left at gRPC defaults.
type KeepaliveConfig struct {
	MaxConnectionIdle   time.Duration
	MaxConnectionAge    time.Duration
	Time                time.Duration
	Timeout             time.Duration
	MinTime             time.Duration
	PermitWithoutStream bool
}

// Server wraps a *grpc.Server and implements worker.Runnable.
type Server struct {
	log     *slog.Logger
	cfg     Config
	gs      *grpc.Server
	health  *health.Server
	methods *methodSet
}

type options struct {
	unaryExtra  []grpc.UnaryServerInterceptor
	streamExtra []grpc.StreamServerInterceptor
}

// Option customizes the server.
type Option func(*options)

// WithUnaryInterceptors appends application interceptors, applied after the
// built-in ones (closest to the handler).
func WithUnaryInterceptors(in ...grpc.UnaryServerInterceptor) Option {
	return func(o *options) { o.unaryExtra = append(o.unaryExtra, in...) }
}

// WithStreamInterceptors appends application STREAM interceptors, applied after
// the built-in ones (closest to the handler) — symmetric to WithUnaryInterceptors.
func WithStreamInterceptors(in ...grpc.StreamServerInterceptor) Option {
	return func(o *options) { o.streamExtra = append(o.streamExtra, in...) }
}

// New builds a Server. Register the services with Install before Start.
func New(log *slog.Logger, cfg Config, opts ...Option) *Server {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if cfg.ShutdownTimeout == 0 {
		cfg.ShutdownTimeout = 10 * time.Second
	}
	cfg.Name = cmp.Or(cfg.Name, defaultName)

	methods := new(methodSet)

	// Order: metrics (outermost) -> recovery -> logging -> errormap (the
	// innermost built-in) -> app interceptors -> handler. Metrics and logging
	// observe the status code errormap already mapped, and metrics also the
	// Internal status recovery makes of a panic; app interceptors see the
	// handler's own error. The server span is opened before the chain, by the
	// stats handler, so every interceptor runs inside it.
	var (
		chain  []grpc.UnaryServerInterceptor
		schain []grpc.StreamServerInterceptor
	)
	if cfg.Metrics != nil {
		m := newRPCMetrics(cfg.Metrics, methods)
		chain = append(chain, metricsUnary(m))
		schain = append(schain, metricsStream(m))
	}
	mapper := errorMapper{policy: cfg.Errors, log: log}
	chain = append(chain, recoveryUnary(log), loggingUnary(log), mapper.unary())
	chain = append(chain, o.unaryExtra...)
	// Same order for streams.
	schain = append(schain, recoveryStream(log), loggingStream(log), mapper.stream())
	schain = append(schain, o.streamExtra...)

	serverOpts := append([]grpc.ServerOption{
		grpc.StatsHandler(serverSpans(cfg.TracerProvider, methods)),
		grpc.ChainUnaryInterceptor(chain...),
		grpc.ChainStreamInterceptor(schain...),
	}, buildTuningOptions(cfg)...)
	serverOpts = append(serverOpts, cfg.ServerOptions...)

	gs := grpc.NewServer(serverOpts...)

	h := health.NewServer()
	healthpb.RegisterHealthServer(gs, h)
	if cfg.EnableReflection {
		reflection.Register(gs)
	}

	return &Server{log: log, cfg: cfg, gs: gs, health: h, methods: methods}
}

// buildTuningOptions translates the performance fields of Config into gRPC
// server options, leaving anything unset at gRPC's defaults.
func buildTuningOptions(cfg Config) []grpc.ServerOption {
	var opts []grpc.ServerOption

	if cfg.MaxRecvMsgSize > 0 {
		opts = append(opts, grpc.MaxRecvMsgSize(cfg.MaxRecvMsgSize))
	}
	if cfg.MaxSendMsgSize > 0 {
		opts = append(opts, grpc.MaxSendMsgSize(cfg.MaxSendMsgSize))
	}
	if cfg.NumStreamWorkers > 0 {
		opts = append(opts, grpc.NumStreamWorkers(cfg.NumStreamWorkers))
	}

	k := cfg.Keepalive
	if k.MaxConnectionIdle != 0 || k.MaxConnectionAge != 0 || k.Time != 0 || k.Timeout != 0 {
		opts = append(opts, grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionIdle: k.MaxConnectionIdle,
			MaxConnectionAge:  k.MaxConnectionAge,
			Time:              k.Time,
			Timeout:           k.Timeout,
		}))
	}
	if k.MinTime != 0 || k.PermitWithoutStream {
		opts = append(opts, grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             k.MinTime,
			PermitWithoutStream: k.PermitWithoutStream,
		}))
	}

	return opts
}

// ServiceRegistrar returns the registrar used to register gRPC services, e.g.
// widgetv1.RegisterWidgetServiceServer(s.ServiceRegistrar(), handler).
func (s *Server) ServiceRegistrar() grpc.ServiceRegistrar { return s.gs }

// Service is the registration seam a gRPC feature implements so the server need
// not know which concrete services exist or import their generated packages: the
// feature owns the generated RegisterXxxServer call, the server just hands it the
// registrar. It mirrors the REST rest.Handle seam, but as an interface because
// a gRPC service registers as a whole unit rather than per route.
//
//	func (h *Handler) Register(reg grpc.ServiceRegistrar) {
//		widgetv1.RegisterWidgetServiceServer(reg, h)
//	}
type Service interface {
	Register(reg grpc.ServiceRegistrar)
}

// Install registers each Service on the server's registrar. Call it once, before
// Start, with the feature handlers — the equivalent of the REST Install function:
//
//	gs.Install(d.WidgetGRPC(ctx), d.OrderGRPC(ctx))
func (s *Server) Install(svcs ...Service) {
	for _, svc := range svcs {
		svc.Register(s.gs)
	}
}

// Name identifies the server in the supervisor and logs.
func (s *Server) Name() string { return s.cfg.Name }

// Addr returns the configured listen address.
func (s *Server) Addr() string { return s.cfg.Addr }

// Start binds a TCP listener on the configured address and serves until Stop.
func (s *Server) Start(ctx context.Context) error {
	var lc net.ListenConfig
	lis, err := lc.Listen(ctx, "tcp", s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("grpc server: listen %s: %w", s.cfg.Addr, err)
	}
	s.log.InfoContext(ctx, "grpc server listening", "name", s.cfg.Name, "addr", s.cfg.Addr)
	return s.Serve(lis)
}

// Serve serves on the provided listener until Stop. It is useful for tests
// (e.g. a bufconn listener) and for callers that manage their own listener.
func (s *Server) Serve(lis net.Listener) error {
	s.methods.load(s.gs)
	s.health.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	if err := s.gs.Serve(lis); err != nil {
		return fmt.Errorf("grpc server: serve: %w", err)
	}
	return nil
}

// Stop gracefully drains in-flight RPCs, falling back to a hard stop if the
// shutdown timeout elapses.
func (s *Server) Stop(ctx context.Context) error {
	s.health.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
	s.log.InfoContext(ctx, "grpc server shutting down", "name", s.cfg.Name)

	done := make(chan struct{})
	go func() {
		s.gs.GracefulStop()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-time.After(s.cfg.ShutdownTimeout):
		s.gs.Stop()
		return nil
	}
}
