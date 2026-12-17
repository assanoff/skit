package mid_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/matryer/is"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/assanoff/skit/errs"
	"github.com/assanoff/skit/rest"
	"github.com/assanoff/skit/rest/mid"
)

// TestChainOrder verifies Chain returns the standard app middleware, and one
// more when a metrics registry is configured.
func TestChainOrder(t *testing.T) {
	is := is.New(t)

	mids := mid.Chain(mid.Config{})
	is.Equal(len(mids), 2) // Errors, Panics

	withMetric := mid.Chain(mid.Config{Metrics: prometheus.NewRegistry()})
	is.Equal(len(withMetric), 3) // + the outcome counter
}

// The chain hides the message of a server fault without any configuration.
func TestChainHidesServerFault(t *testing.T) {
	is := is.New(t)

	mids := mid.Chain(mid.Config{})
	h := rest.ChainMiddleware(func(_ context.Context, _ *http.Request) rest.ResponseEncoder {
		return errs.Newf(errs.Internal, "secret %q", "detail")
	}, mids...)

	resp := h(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	e, ok := resp.(*errs.Error)
	is.True(ok)
	is.Equal(e.Message, "internal server error") // hidden by the chain
}
