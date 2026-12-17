package mid

import (
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/assanoff/skit/errs"
	"github.com/assanoff/skit/rest"
)

// Config configures the standard application middleware chain built by Chain.
type Config struct {
	// Errors is how the chain answers with errors: their codes, translation and
	// what a client sees of a server fault. The zero value hides the messages of
	// server faults. Give grpcserver.Config the same value.
	Errors errs.Policy
	// Logger receives the server faults (Errors) and the recovered panics
	// (Panics); nil disables that logging.
	Logger *slog.Logger
	// Metrics is the registry of skit_rest_outcomes_total, the requests by
	// outcome: the code of an *errs.Error response, "unknown" for an error of
	// another type, else "ok". nil disables it.
	Metrics prometheus.Registerer
}

// Chain returns the standard skit application middleware in order,
// outermost first: the outcome counter (with Config.Metrics) -> Errors ->
// Panics. Panics (innermost) turns a handler panic into an Internal error;
// Errors logs a server fault, hides its message from the client and translates
// the result; the counter counts what the client gets.
//
// It is the SDK core only. Wrap it with your app's own middleware: put
// request-context parsing OUTSIDE it (so the language is in the context before
// Errors reads it) and per-record translation INSIDE it, e.g.
//
//	mids := append([]rest.MidFunc{reqctx.Middleware()}, mid.Chain(cfg)...)
//	mids = append(mids, translationrest.MiddlewareWithLang(...))
//	r := router.New(mids...)
//
// Per-handler middleware (CacheControl, ETag, auth) are attached at the route,
// not here.
func Chain(cfg Config) []rest.MidFunc {
	mids := make([]rest.MidFunc, 0, 3)
	if cfg.Metrics != nil {
		mids = append(mids, metrics(newOutcomes(cfg.Metrics)))
	}
	return append(mids, Errors(cfg.Errors, cfg.Logger), Panics(cfg.Logger))
}
