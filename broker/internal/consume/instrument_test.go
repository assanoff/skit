package consume_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/matryer/is"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/broker/internal/consume"
	"github.com/assanoff/skit/otel"
)

const consumedWant = `
# HELP skit_broker_consumed_total Messages handled, by consumer and action: ack, requeue, discard or panic.
# TYPE skit_broker_consumed_total counter
skit_broker_consumed_total{action="ack",consumer="orders"} 1
skit_broker_consumed_total{action="discard",consumer="orders"} 3
skit_broker_consumed_total{action="panic",consumer="orders"} 1
skit_broker_consumed_total{action="requeue",consumer="orders"} 3
`

// Every attempt is recorded under its outcome: a failure the message is retried
// after, one it is given up on — Permanent or the last attempt — and a panic. A
// delivery the envelope rejects is given up on too.
func TestMetricsRecordAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		is := is.New(t)
		reg := prometheus.NewRegistry()
		handle := func(h broker.Handler) {
			cfg := config(h)
			cfg.Metrics = reg
			cfg.Backoff.MaxAttempts = 3
			consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid"))
		}

		failed, _ := failures(errDown, errDown, errDown)
		handle(failed) // two requeues and a discard
		permanent, _ := failures(broker.Permanent(errDown))
		handle(permanent) // discard
		ok, _ := failures(errDown)
		handle(func(ctx context.Context, m broker.Message) error {
			err := ok(ctx, m)
			if err != nil {
				panic(err)
			}
			return nil
		}) // panic, ack
		returned, _ := failures(errDown)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		cfg := config(returned)
		cfg.Metrics = reg
		consume.New(cfg).Handle(ctx, delivery(t, "order.paid"))                   // requeue
		consume.New(cfg).Handle(t.Context(), consume.Delivery{Body: []byte("{")}) // discard

		is.NoErr(testutil.GatherAndCompare(reg, strings.NewReader(consumedWant), "skit_broker_consumed_total"))
		n, err := testutil.GatherAndCount(reg, "skit_broker_handle_duration_seconds")
		is.NoErr(err)
		is.Equal(n, 1) // one duration series per consumer
	})
}

// Before the first message every action is at 0, under the default name.
func TestMetricsDefaultConsumer(t *testing.T) {
	is := is.New(t)
	reg := prometheus.NewRegistry()

	consume.New(consume.Config{Metrics: reg})

	want := `
# HELP skit_broker_consumed_total Messages handled, by consumer and action: ack, requeue, discard or panic.
# TYPE skit_broker_consumed_total counter
skit_broker_consumed_total{action="ack",consumer="default"} 0
skit_broker_consumed_total{action="discard",consumer="default"} 0
skit_broker_consumed_total{action="panic",consumer="default"} 0
skit_broker_consumed_total{action="requeue",consumer="default"} 0
`
	is.NoErr(testutil.GatherAndCompare(reg, strings.NewReader(want), "skit_broker_consumed_total"))
}

// errorType returns the error.type attribute of span.
func errorType(span sdktrace.ReadOnlySpan) string {
	for _, kv := range span.Attributes() {
		if kv.Key == "error.type" {
			return kv.Value.AsString()
		}
	}
	return ""
}

// The consumer span continues the trace the message was created in and links
// to it; the handler runs under it.
func TestSpanContinuesCreationTrace(t *testing.T) {
	is := is.New(t)
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	ctx, request := tp.Tracer("t").Start(t.Context(), "POST /widgets")
	created := request.SpanContext()
	d := delivery(t, "widget.created")
	d.Topic, d.Headers = "widgets", otel.Carrier(ctx)
	request.End()
	var inSpan trace.SpanContext
	cfg := config(func(ctx context.Context, _ broker.Message) error {
		inSpan = trace.SpanContextFromContext(ctx)
		return nil
	})
	cfg.System, cfg.TracerProvider = "rabbitmq", tp

	consume.New(cfg).Handle(t.Context(), d)

	process := rec.Ended()[1]
	is.Equal(process.Name(), "process widgets")
	is.Equal(process.SpanKind(), trace.SpanKindConsumer)
	is.Equal(process.Parent().SpanID(), created.SpanID())
	is.Equal(process.SpanContext().TraceID(), created.TraceID())
	is.Equal(len(process.Links()), 1)
	is.Equal(process.Links()[0].SpanContext.SpanID(), created.SpanID())
	is.Equal(inSpan.SpanID(), process.SpanContext().SpanID())
	is.Equal(process.Status().Code, codes.Unset)
}

// codeError is an error with an error.type of its own.
type codeError struct{}

func (codeError) Error() string { return "no such order" }

func (codeError) ErrorType() string { return "not_found" }

// Every attempt is a span; a failed one carries the error of the handler.
func TestSpanCarriesHandlerError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		is := is.New(t)
		rec := tracetest.NewSpanRecorder()
		h, _ := failures(errors.New("db is down"), broker.Permanent(codeError{}))
		cfg := config(h)
		cfg.TracerProvider = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))

		consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid"))

		spans := rec.Ended()
		is.Equal(len(spans), 2)
		is.Equal(spans[0].Name(), "process") // no topic routed
		is.True(!spans[0].Parent().IsValid())
		is.Equal(spans[0].Status(), sdktrace.Status{Code: codes.Error, Description: "db is down"})
		is.Equal(spans[1].Status(), sdktrace.Status{Code: codes.Error, Description: "no such order"})
		is.Equal(errorType(spans[1]), "not_found")
	})
}
