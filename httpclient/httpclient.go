package httpclient

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"

	"github.com/assanoff/skit/httpmw"
)

// DefaultTimeout is the per-request client timeout when Config.Timeout is unset.
const DefaultTimeout = 30 * time.Second

// maxErrorBody caps how much of a non-2xx response body is read into a
// StatusError, so a large/hostile error page cannot balloon memory.
const maxErrorBody = 8 << 10

// Config assembles an upstream HTTP client. All fields are optional except that
// OAuth2, when set, requires its own required fields. The zero Config yields a
// plain client with DefaultTimeout and no retry/auth.
type Config struct {
	// Name names the client in its metrics, the client label (default
	// "default"); give each client its own, e.g. the upstream's name.
	Name string
	// Metrics is the registry of the request metrics
	// (skit_http_client_requests_total,
	// skit_http_client_request_duration_seconds); nil disables them.
	Metrics prometheus.Registerer
	// Timeout is the per-request client timeout (default DefaultTimeout). It
	// bounds the whole call including retries.
	Timeout time.Duration
	// Retry, when non-nil, wraps the transport in retry: 429 and 503 by
	// default (RetryConfig.Statuses), honoring Retry-After; RetryConfig.Retry
	// decides instead, transport errors included. The IdempotencyHeader is
	// set before it, so Retry can retry a POST that carries one.
	Retry *httpmw.RetryConfig
	// OAuth2, when non-nil, adds a client_credentials bearer token.
	OAuth2 *OAuth2Config
	// UserAgent, when non-empty, sets the User-Agent header (product name).
	UserAgent string
	// Version, Environment refine the User-Agent to "product/version (env)".
	Version     string
	Environment string
	// IdempotencyHeader, when non-empty, injects an idempotency key per call
	// under this header, the same for all its retries. A request that already
	// carries the header keeps its value.
	IdempotencyHeader string
	// Headers are static headers set on every request.
	Headers map[string]string
	// Base is the innermost (wire) transport (default http.DefaultTransport).
	// Business requests and the OAuth2 token fetch both go over it.
	Base http.RoundTripper
	// TracerProvider records a client span per attempt; nil → the global
	// provider.
	TracerProvider trace.TracerProvider
}

// New builds an *http.Client with the composed transport. It returns an error
// only when OAuth2 is set but invalid.
func New(cfg Config) (*http.Client, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	// Innermost: OAuth2 bearer over the wire transport, or the wire transport
	// itself. Retry/headers are layered above this so they re-run per attempt.
	base := cfg.Base
	if base == nil {
		base = http.DefaultTransport
	}
	if cfg.OAuth2 != nil {
		oauthRT, err := OAuth2Transport(*cfg.OAuth2, base)
		if err != nil {
			return nil, err
		}
		base = oauthRT
	}

	// Outermost first: the idempotency key is set once per call, so every
	// attempt of the retry below carries it; then per-request decorations.
	var mws []httpmw.Middleware
	if cfg.IdempotencyHeader != "" {
		mws = append(mws, httpmw.IdempotencyKey(cfg.IdempotencyHeader))
	}
	if cfg.Retry != nil {
		mws = append(mws, httpmw.Retry(*cfg.Retry))
	}
	if cfg.UserAgent != "" {
		mws = append(mws, httpmw.UserAgent(cfg.UserAgent, cfg.Version, cfg.Environment))
	}
	for k, v := range cfg.Headers {
		mws = append(mws, httpmw.SetHeader(k, v))
	}
	// Innermost of the decorations: the span of an attempt sees its final
	// headers, and every attempt gets its own span and traceparent. The
	// metrics below the span record each attempt with its span as the
	// exemplar.
	mws = append(mws, clientSpan(cfg.TracerProvider))
	if cfg.Metrics != nil {
		mws = append(mws, metricsTransport(newClientMetrics(cfg.Metrics, cmp.Or(cfg.Name, "default"))))
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: httpmw.Chain(base, mws...),
	}, nil
}

// StatusError is returned by DoJSON when the upstream responds with a non-2xx
// status. It carries the status and a (capped) snapshot of the body so callers
// can branch on StatusCode with errors.As and surface the upstream message.
type StatusError struct {
	StatusCode int
	Status     string
	Body       []byte
}

// Error reports the status and, when present, the body snapshot.
func (e *StatusError) Error() string {
	if len(e.Body) > 0 {
		return fmt.Sprintf("http %s: %s", e.Status, e.Body)
	}
	return "http " + e.Status
}

// DoJSON sends req through c, and on a 2xx response decodes the JSON body into
// out (skip decoding by passing a nil out). A non-2xx response yields a
// *StatusError; a transport error is returned as-is. The response body is always
// closed. An empty 2xx body is not an error (out is left unchanged).
func DoJSON(c *http.Client, req *http.Request, out any) error {
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("httpclient: do: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return &StatusError{StatusCode: resp.StatusCode, Status: resp.Status, Body: body}
	}

	if out == nil {
		return nil
	}
	if err := json.UnmarshalDecode(jsontext.NewDecoder(resp.Body), out); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("httpclient: decode response: %w", err)
	}
	return nil
}
