package httpmw

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/assanoff/skit/retry"
)

// RetryConfig configures a RetryTransport.
type RetryConfig struct {
	// Backoff drives the delay between attempts and the total-attempt budget via
	// its MaxAttempts field. MaxAttempts <= 1 disables retries (a single try).
	Backoff retry.Backoff
	// Statuses are the response status codes that trigger a retry. When empty it
	// defaults to {429 Too Many Requests, 503 Service Unavailable}.
	Statuses []int
	// Retry, when set, decides in place of Statuses whether to retry an
	// attempt: resp is nil when err is not. By default a transport error is
	// never retried, since the server may have got the request: a retry on one
	// can run a POST twice, so keep it to idempotent methods or to requests
	// with an idempotency key (IdempotencyKey).
	Retry func(req *http.Request, resp *http.Response, err error) bool
	// DisableRetryAfter turns off honoring the server's Retry-After header. By
	// default (false) a Retry-After value (delta-seconds or HTTP-date) on a
	// retryable response is used in preference to the backoff delay, clamped to
	// Backoff.Max when Max > 0.
	DisableRetryAfter bool
	// Rand returns a pseudo-random value in [0,1) used for backoff jitter. It
	// defaults to math/rand/v2; override it in tests for determinism.
	Rand func() float64
}

// RetryTransport is an http.RoundTripper that retries retryable responses
// according to its RetryConfig. The zero value is not usable; build it with
// NewRetryTransport.
type RetryTransport struct {
	next     http.RoundTripper
	statuses map[int]bool
	cfg      RetryConfig
}

// resendKey is the context key of the resend count RetryTransport records.
type resendKey struct{}

// NewRetryTransport wraps next (or http.DefaultTransport when nil) with retry
// behavior. The result is safe for concurrent use if next is.
func NewRetryTransport(next http.RoundTripper, cfg RetryConfig) *RetryTransport {
	if next == nil {
		next = http.DefaultTransport
	}
	if cfg.Rand == nil {
		cfg.Rand = rand.Float64
	}
	statuses := cfg.Statuses
	if len(statuses) == 0 {
		statuses = []int{http.StatusTooManyRequests, http.StatusServiceUnavailable}
	}
	set := make(map[int]bool, len(statuses))
	for _, s := range statuses {
		set[s] = true
	}
	return &RetryTransport{next: next, statuses: set, cfg: cfg}
}

// RoundTrip executes the request, retrying on configured statuses until the
// attempt budget is exhausted or the context is canceled. The request body is
// rewound between attempts.
func (t *RetryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	getBody, err := rewindable(req)
	if err != nil {
		return nil, err
	}

	// The only per-attempt mutation is reassigning req.Body below; Header and URL
	// are read-only here. So, per the http.RoundTripper contract forbidding us to
	// mutate the caller's request, a shallow struct copy is enough to isolate that
	// assignment — and only when there is a body to replay. A bodyless request is
	// never mutated, so it is passed through untouched, avoiding req.Clone's deep
	// Header/URL copy on the common path.
	if getBody != nil {
		clone := *req
		req = &clone
	}

	maxAttempts := max(t.cfg.Backoff.MaxAttempts, 1)

	var resp *http.Response
	for attempt := 1; ; attempt++ {
		if getBody != nil {
			body, bErr := getBody()
			if bErr != nil {
				return nil, bErr
			}
			req.Body = body
		}

		resp, err = t.next.RoundTrip(attemptRequest(req, attempt))
		if attempt >= maxAttempts || !t.retry(req, resp, err) {
			return resp, err
		}

		delay := t.delay(attempt, resp)
		if resp != nil {
			// Close lets the connection be reused for the retry: since Go 1.27
			// net/http drains a small unread HTTP/1 body on Close by itself.
			_ = resp.Body.Close()
		}

		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(delay):
		}
	}
}

// retry reports whether to retry the attempt that gave resp and err: as
// RetryConfig.Retry says when set, otherwise on a status of Statuses.
func (t *RetryTransport) retry(req *http.Request, resp *http.Response, err error) bool {
	if t.cfg.Retry != nil {
		return t.cfg.Retry(req, resp, err)
	}
	return err == nil && t.statuses[resp.StatusCode]
}

// delay picks the wait before the next attempt: the Retry-After header when
// present and honored, otherwise the backoff delay for this attempt. A failed
// attempt has no response, so no header.
func (t *RetryTransport) delay(attempt int, resp *http.Response) time.Duration {
	if resp != nil && !t.cfg.DisableRetryAfter {
		if d, ok := retryAfter(resp.Header.Get("Retry-After")); ok {
			if maxDelay := t.cfg.Backoff.Max; maxDelay > 0 && d > maxDelay {
				d = maxDelay
			}
			return d
		}
	}
	return t.cfg.Backoff.NextWithRand(attempt, t.cfg.Rand())
}

// ResendCount returns how many times RetryTransport has resent the request
// whose context is ctx: 0 for the first attempt, n for the n-th retry. A
// transport below the retry reads it, e.g. for the http.request.resend_count
// attribute of the attempt's client span.
func ResendCount(ctx context.Context) int {
	n, _ := ctx.Value(resendKey{}).(int)
	return n
}

// attemptRequest returns req for the first attempt and, for a retry, a shallow
// copy whose context carries the resend count (see ResendCount).
func attemptRequest(req *http.Request, attempt int) *http.Request {
	if attempt == 1 {
		return req
	}
	return req.WithContext(context.WithValue(req.Context(), resendKey{}, attempt-1))
}

// rewindable returns a function that yields a fresh body reader for each
// attempt, or nil when the request has no body. It buffers the body in memory
// when the request cannot otherwise be replayed.
func rewindable(req *http.Request) (func() (io.ReadCloser, error), error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, nil
	}
	if req.GetBody != nil {
		return req.GetBody, nil
	}
	buf, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("httpmw: buffer request body: %w", err)
	}
	return func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(buf)), nil
	}, nil
}

// retryAfter parses an RFC 7231 Retry-After value, either delta-seconds or an
// HTTP-date. A past or unparseable date yields (0, false).
func retryAfter(v string) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if when, err := http.ParseTime(v); err == nil {
		d := max(time.Until(when), 0)
		return d, true
	}
	return 0, false
}
