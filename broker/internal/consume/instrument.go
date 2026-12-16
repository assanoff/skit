package consume

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/broker/internal/brokertrace"
	"github.com/assanoff/skit/internal/prom"
)

// The consumer metrics are named skit_broker_*.
const (
	metricsNamespace = "skit"
	metricsSubsystem = "broker"
)

// scope names the tracer of the consumers; it stays the one of the broker
// package, where the consumer span is documented.
const scope = "github.com/assanoff/skit/broker"

// consumerKey is the name of a consumer in its metrics and logs.
const consumerKey = "consumer"

// action is the outcome of one attempt at a message, its label in the metrics.
type action string

const (
	// actionAck: the handler succeeded.
	actionAck action = "ack"
	// actionRequeue: the handler failed, the message is tried again.
	actionRequeue action = "requeue"
	// actionDiscard: the consumer gives the message up.
	actionDiscard action = "discard"
	// actionPanic is the label of an attempt that panicked, whatever comes next.
	actionPanic action = "panic"
)

// startProcess opens the consumer span of msg under the context msg was created
// in, linked to it as well; without one the span continues ctx.
func startProcess(ctx context.Context, tracer trace.Tracer, system string, msg broker.Message) (context.Context, trace.Span) {
	name := "process"
	attrs := []attribute.KeyValue{
		semconv.MessagingOperationName("process"),
		semconv.MessagingOperationTypeProcess,
		semconv.MessagingMessageID(msg.ID),
	}
	if msg.Topic != "" {
		name += " " + msg.Topic
		attrs = append(attrs, semconv.MessagingDestinationName(msg.Topic))
	}
	if system != "" {
		attrs = append(attrs, semconv.MessagingSystemKey.String(system))
	}
	opts := []trace.SpanStartOption{trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(attrs...)}
	if created := brokertrace.Created(msg.Headers); created.IsValid() {
		ctx = trace.ContextWithRemoteSpanContext(ctx, created)
		opts = append(opts, trace.WithLinks(trace.Link{SpanContext: created}))
	}
	return tracer.Start(ctx, name, opts...) //nolint:spancheck // attempt ends it
}

// consumerMetrics are the metrics of one consumer:
//
//	skit_broker_consumed_total{consumer,action}   — attempts by outcome
//	skit_broker_handle_duration_seconds{consumer} — duration of the handler
type consumerMetrics struct {
	consumed map[action]prometheus.Counter
	duration prometheus.Observer
}

// newConsumerMetrics builds the metrics of the consumer name and registers them
// on reg. The consumers on one registry share the metrics, each under its own
// name; the counters of every action start at 0.
func newConsumerMetrics(reg prometheus.Registerer, name string) *consumerMetrics {
	consumed := prom.MustRegister(reg, prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: metricsNamespace, Subsystem: metricsSubsystem,
		Name: "consumed_total",
		Help: "Messages handled, by consumer and action: ack, requeue, discard or panic.",
	}, []string{consumerKey, "action"}))
	duration := prom.MustRegister(reg, prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: metricsNamespace, Subsystem: metricsSubsystem,
		Name:    "handle_duration_seconds",
		Help:    "Duration of the message handler, by consumer.",
		Buckets: prom.DurationBuckets(),
	}, []string{consumerKey}))
	m := &consumerMetrics{
		consumed: make(map[action]prometheus.Counter),
		duration: duration.WithLabelValues(name),
	}
	for _, act := range []action{actionAck, actionRequeue, actionDiscard, actionPanic} {
		m.consumed[act] = consumed.WithLabelValues(name, string(act))
	}
	return m
}

// record records an attempt that took d: a panic as such, else its action.
func (m *consumerMetrics) record(ctx context.Context, d time.Duration, act action, panicked bool) {
	prom.ObserveDuration(ctx, m.duration, d)
	if panicked {
		act = actionPanic
	}
	m.consumed[act].Inc()
}
