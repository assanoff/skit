// Package mid provides application-layer middleware: rest.MidFunc values
// that wrap a typed rest.HandlerFunc and operate on the ResponseEncoder it returns (the
// typed value), not on raw bytes.
//
// It is the typed-layer twin of the root middleware package, which holds the
// net/http transport middleware (func(http.Handler) http.Handler). Apply these via router.New,
// router.UseApp, router.WithApp, or a per-route handle — never router.Use, which
// takes transport middleware. See the router package for the two-layer model and
// the Use/UseApp, With/WithApp, Handle/HandleApp method pairs.
//
// # Middleware
//
//   - Chain(Config): the standard application chain in order: the outcome
//     counter, Errors, Panics. Wrap it with your own request-context (outside)
//     and translation (inside) middleware. With Config.Metrics set, the
//     outermost counter records skit_rest_outcomes_total by code: the code of an
//     *errs.Error response ("not_found", "internal"), "unknown" for an error of
//     another type, else "ok" — the domain code rather than the HTTP status.
//   - Panics(log): recover a panic from a typed handler into an Internal
//     *errs.Error so it flows through the pipeline (hidden, translated,
//     JSON-encoded) instead of a bare 500. Innermost of the chain.
//   - Errors(policy, log): answer with the errors as an errs.Policy says, the
//     one of the gRPC server too: give an error its code, log a 5xx with its
//     cause and mark the active OpenTelemetry span failed with the code as
//     error.type, hide its message from the client and translate the result.
//     Place it outside the auth and validation middleware, whose errors it
//     handles as well.
//   - CacheControl(maxAge, vary...): set Cache-Control/Vary on successful
//     responses. Attach per handler or group, the developer's choice.
//   - ETag(): add a strong ETag to successful responses and answer a matching
//     If-None-Match with 304. Attach per handler or group.
//
// CacheControl and ETag set response headers, which the typed ResponseEncoder cannot
// express, so they reach the ResponseWriter via rest.GetWriter (installed by the
// HandlerFunc.ServeHTTP boundary). They only set headers — never call
// WriteHeader — so Respond stays the single writer and they compose in any
// order. Off the boundary (a handler called directly) GetWriter is nil and they
// are no-ops.
package mid
