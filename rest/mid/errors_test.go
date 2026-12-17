package mid_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/matryer/is"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/assanoff/skit/errs"
	"github.com/assanoff/skit/rest"
	"github.com/assanoff/skit/rest/mid"
)

// run drives a middleware-wrapped handler that returns the given ResponseEncoder.
func run(mw rest.MidFunc, resp rest.ResponseEncoder) rest.ResponseEncoder {
	h := mw(func(context.Context, *http.Request) rest.ResponseEncoder {
		return resp
	})
	return h(context.Background(), httptest.NewRequest(http.MethodGet, "/", http.NoBody))
}

// bodyError is an error of a service with a body of its own.
type bodyError struct{ status int }

func (e bodyError) Error() string   { return "own: pq host=10.0.0.5" }
func (e bodyError) HTTPStatus() int { return e.status }

func (e bodyError) Encode() (data []byte, contentType string, err error) {
	return []byte(`{"own":"pq host=10.0.0.5"}`), "application/json", nil
}

// A server fault is logged with its cause, and the client gets its code
// without the message; ShowInternal sends the message too.
func TestErrorsHidesServerFault(t *testing.T) {
	is := is.New(t)
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	fault := errs.Wrapf(errs.Unavailable, errors.New("pq host=10.0.0.5"), "load widget")

	got, ok := run(mid.Errors(errs.Policy{}, log), fault).(*errs.Error)
	is.True(ok)
	is.Equal(got.Code, errs.Unavailable)
	is.Equal(got.Message, "internal server error")
	is.True(strings.Contains(buf.String(), "request failed"))
	is.True(strings.Contains(buf.String(), `"code":"unavailable"`))
	is.True(strings.Contains(buf.String(), "pq host=10.0.0.5")) // the log has the cause

	got, ok = run(mid.Errors(errs.Policy{ShowInternal: true}, nil), fault).(*errs.Error)
	is.True(ok)
	is.Equal(got.Message, "load widget: pq host=10.0.0.5")
}

// A client error goes to the client as it is and is not logged, and a response
// that is no error is not touched.
func TestErrorsPassesTheRest(t *testing.T) {
	is := is.New(t)
	var buf bytes.Buffer
	mw := mid.Errors(errs.Policy{}, slog.New(slog.NewJSONHandler(&buf, nil)))

	missing := errs.Newf(errs.NotFound, "widget 7 not found")
	is.Equal(run(mw, missing), missing)
	gone := errs.From(fmt.Errorf("query: %w", context.Canceled))
	is.Equal(run(mw, gone), gone) // the client went away: no server fault
	success := rest.JSON("ok")
	is.Equal(run(mw, success), success)
	is.Equal(run(mw, nil), nil)
	is.Equal(buf.Len(), 0)
}

// An error with a body of its own keeps it, unless it is a server fault: that
// one is logged and hidden, and keeps its status.
func TestErrorsOwnType(t *testing.T) {
	is := is.New(t)
	var buf bytes.Buffer
	mw := mid.Errors(errs.Policy{}, slog.New(slog.NewJSONHandler(&buf, nil)))

	is.Equal(run(mw, bodyError{http.StatusPaymentRequired}), bodyError{http.StatusPaymentRequired})
	is.Equal(buf.Len(), 0)

	got, ok := run(mw, bodyError{http.StatusBadGateway}).(*errs.Error)
	is.True(ok)
	is.Equal(got.HTTPStatus(), http.StatusBadGateway)
	is.Equal(got.Message, "internal server error")
	is.True(strings.Contains(buf.String(), `"err":"own: pq host=10.0.0.5"`))
}

// Convert gives an error of the service its code and status, and Translate
// gets the result with the context of the request.
func TestErrorsPolicy(t *testing.T) {
	is := is.New(t)
	errNoMoney := errors.New("no money")
	type langKey struct{}
	p := errs.Policy{
		Convert: func(_ context.Context, err error) *errs.Error {
			if errors.Is(err, errNoMoney) {
				return errs.New(errs.FailedPrecondition, err).
					WithHTTPStatus(http.StatusPaymentRequired)
			}
			return nil
		},
		Translate: func(ctx context.Context, e *errs.Error) *errs.Error {
			out := *e
			out.Message = fmt.Sprint(ctx.Value(langKey{}), ": ", e.Message)
			return &out
		},
	}
	h := mid.Errors(p, nil)(func(context.Context, *http.Request) rest.ResponseEncoder {
		return errs.From(fmt.Errorf("pay: %w", errNoMoney))
	})

	ctx := context.WithValue(t.Context(), langKey{}, "ru")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodPost, "/", http.NoBody))
	is.Equal(w.Code, http.StatusPaymentRequired)
	is.Equal(w.Body.String(), `{"code":"failed_precondition","detail":"ru: pay: no money"}`)
}

// A 5xx error marks the request's span failed with the domain code as
// error.type and adds no exception event; a 4xx leaves the span alone.
func TestErrorsMarksSpan(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     *errs.Error
		status  codes.Code
		errType string
	}{
		{
			name:    "server fault",
			err:     errs.Newf(errs.Internal, "db exploded"),
			status:  codes.Error,
			errType: "internal",
		},
		{
			name:   "client error",
			err:    errs.Newf(errs.NotFound, "missing"),
			status: codes.Unset,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			is := is.New(t)
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
			ctx, span := tp.Tracer("test").Start(t.Context(), "GET /x")
			h := mid.Errors(errs.Policy{}, nil)(
				func(context.Context, *http.Request) rest.ResponseEncoder {
					return tc.err
				})

			h(ctx, httptest.NewRequestWithContext(ctx, http.MethodGet, "/x", nil))
			span.End()

			got := rec.Ended()
			is.Equal(len(got), 1)
			is.Equal(got[0].Status().Code, tc.status)
			is.Equal(len(got[0].Events()), 0) // no exception event
			set := attribute.NewSet(got[0].Attributes()...)
			errType, _ := set.Value(semconv.ErrorTypeKey)
			is.Equal(errType.AsString(), tc.errType)
		})
	}
}
