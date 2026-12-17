package mid

import (
	"context"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel/trace"

	"github.com/assanoff/skit/errs"
	skotel "github.com/assanoff/skit/otel"
	"github.com/assanoff/skit/rest"
)

// Errors returns application middleware that answers with the errors of the
// handler as p says; give the gRPC server the same p.
//
// p.From gives an *errs.Error response its code and message. A server fault
// (5xx) marks the OpenTelemetry span failed, with the code as error.type, and
// is logged to log with the error the handler returned; the access log covers
// the rest. Then p.Public hides the message of a server fault from the client
// and translates the result.
//
// An error of a type of your own that is a response itself (Encode and
// HTTPStatus) goes to the client as it is, unless its status is 5xx: then it is
// handled as an Internal *errs.Error with that status. Other responses pass
// through. A nil log records only the span.
//
// Place it outside the middleware that returns errors of its own, such as auth.
func Errors(p errs.Policy, log *slog.Logger) rest.MidFunc {
	return func(next rest.HandlerFunc) rest.HandlerFunc {
		return func(ctx context.Context, r *http.Request) rest.ResponseEncoder {
			resp := next(ctx, r)
			e := failure(ctx, p, resp)
			if e == nil {
				return resp
			}
			if e.ServerFault() {
				// The status description is replaced by otelhttp from the response
				// code; error.type and the log line below carry the detail.
				skotel.SetError(trace.SpanFromContext(ctx), e)
				if log != nil {
					log.ErrorContext(ctx, "request failed",
						"code", e.CodeStr, "status", e.HTTPStatus(), "err", resp)
				}
			}
			return p.Public(ctx, e)
		}
	}
}

// ownError is an error of a type of the service that is a response itself.
type ownError interface {
	error
	HTTPStatus() int
}

// failure returns the error of p for resp, or nil: resp is no error, or an error
// of a type of its own that answers for itself.
func failure(ctx context.Context, p errs.Policy, resp rest.ResponseEncoder) *errs.Error {
	switch v := resp.(type) {
	case *errs.Error:
		return p.From(ctx, v)
	case ownError:
		status := v.HTTPStatus()
		if status < http.StatusInternalServerError {
			return nil
		}
		e := *p.From(ctx, v) // a copy: v may wrap a shared error
		if e.Code == errs.Internal {
			return e.WithHTTPStatus(status)
		}
		return &e
	}
	return nil
}
