// Package httpmw provides outbound HTTP-client middleware: composable
// http.RoundTripper wrappers for resilient calls to upstream services.
//
// RetryTransport retries throttled/unavailable responses (429 and 503 by
// default) using the shared retry.Backoff policy, honoring a server-supplied
// Retry-After header (RFC 7231 §7.1.3) when present. It rewinds the request body
// between attempts (buffering in memory when the body is not otherwise
// replayable) and aborts as soon as the request context is canceled. Wrap it
// around any http.RoundTripper (or http.DefaultTransport when nil) and install
// it on an http.Client.
//
// # Usage
//
//	client := &http.Client{
//		Transport: httpmw.NewRetryTransport(nil, httpmw.RetryConfig{
//			Backoff: retry.Backoff{
//				Base: 200 * time.Millisecond, Max: 5 * time.Second,
//				MaxAttempts: 4, Jitter: 0.2,
//			},
//		}),
//	}
//	resp, err := client.Get("https://upstream/api")
//
// # Middleware
//
// A Middleware wraps an http.RoundTripper; Chain composes several over a base
// transport (http.DefaultTransport when nil), the first outermost:
//
//	client := &http.Client{Transport: httpmw.Chain(nil,
//		httpmw.IdempotencyKey(""), // one key for all the attempts of a call
//		httpmw.Retry(cfg),
//		httpmw.UserAgent("billing", version, env), // set on each attempt
//		httpmw.SetHeader("X-Tenant", tenant),
//	)}
//
// The middleware of the package:
//
//   - Retry(cfg): RetryTransport as a Middleware.
//   - IdempotencyKey(header): a fresh UUID under header (default
//     "Idempotency-Key") unless the request carries one; outside Retry, so the
//     attempts share it.
//   - UserAgent(product, version, env): "product/version (env)".
//   - SetHeader(key, value): a static header on every request.
//
// # Config
//
// RetryConfig fields:
//
//   - Backoff (retry.Backoff): inter-attempt delay and the total-attempt budget
//     via MaxAttempts. MaxAttempts <= 1 disables retries (a single try).
//   - Statuses ([]int): status codes that trigger a retry. Empty defaults to
//     {429 Too Many Requests, 503 Service Unavailable}.
//   - Retry (func(req, resp, err) bool): decides in place of Statuses, a
//     transport error included (resp is nil then). Without it a transport
//     error is never retried: the server may have got the request, so keep
//     such retries to idempotent methods or to an idempotency key.
//   - DisableRetryAfter (bool): when false (default), a retryable response's
//     Retry-After value (delta-seconds or HTTP-date) is preferred over the
//     backoff delay, clamped to Backoff.Max when Max > 0.
//   - Rand (func() float64): source of backoff jitter in [0,1); defaults to
//     math/rand/v2. Override for deterministic tests.
//
// A Retry that retries the transport errors of a GET and a 503 of any request:
//
//	Retry: func(req *http.Request, resp *http.Response, err error) bool {
//	    if err != nil {
//	        return req.Method == http.MethodGet
//	    }
//	    return resp.StatusCode == http.StatusServiceUnavailable
//	},
//
// # Resend count
//
// Each retry goes down the chain with ResendCount(ctx) set to its number (1,
// 2, …); the first attempt reads 0. A transport below the retry uses it, e.g.
// httpclient for the http.request.resend_count attribute of the attempt's span.
package httpmw
