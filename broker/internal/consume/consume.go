package consume

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/otel"
	"github.com/assanoff/skit/retry"
	"github.com/assanoff/skit/safetick"
)

// Delivery is one message as the transport received it.
type Delivery struct {
	Body []byte
	// Headers are every header of the delivery, the wire content type under
	// content-type.
	Headers map[string]string
	// Topic is the destination the message was delivered from.
	Topic string
	// LogArgs place the delivery in its transport, such as the partition and
	// the offset; they go into every log record about it.
	LogArgs []any
}

// Verdict is what the adapter does with a delivery Handle is done with.
type Verdict int

const (
	// Done drops the delivery: the message is handled, or stored by the
	// dead-letter func.
	Done Verdict = iota
	// Discard drops the delivery of a message that failed for good and that
	// no dead-letter func stored.
	Discard
	// Return gives the delivery back, for the broker to deliver it again: the
	// consumer stops, or has held the message for Config.Hold.
	Return
)

// Config configures a Runner.
type Config struct {
	// Log receives the failed attempts and the messages given up on. Required.
	Log *slog.Logger
	// Name names the consumer in the logs and metrics (default "default").
	Name string
	// System is messaging.system of the consumer span: "rabbitmq", "kafka".
	System string
	// Envelope unpacks the deliveries. Required.
	Envelope broker.Envelope
	// Handler handles the messages. Required.
	Handler broker.Handler
	// Backoff is the pause before the next attempt at a message; a zero field
	// keeps its default: Base 1s, Factor 2, Max 30s. MaxAttempts 0 retries
	// without limit.
	Backoff retry.Backoff
	// DeadLetter takes the messages given up on; nil discards them.
	DeadLetter broker.DeadLetterFunc
	// Hold bounds how long a message is retried before it goes back to the
	// broker: no attempt starts after it; 0 — no bound.
	Hold time.Duration
	// Timeout bounds one attempt: the context of the handler ends after it,
	// and an attempt that ends so fails and counts towards MaxAttempts; 0 —
	// no bound.
	Timeout time.Duration
	// Metrics is the registry for the consumer metrics; nil — metrics off.
	Metrics prometheus.Registerer
	// TracerProvider records the consumer span of every attempt; nil → the
	// global provider.
	TracerProvider trace.TracerProvider
}

// Runner takes the deliveries of one consumer through its handler.
type Runner struct {
	cfg     Config
	metrics *consumerMetrics
	tracer  trace.Tracer
	stop    chan struct{}
	once    sync.Once
}

// New builds a Runner.
func New(cfg Config) *Runner {
	cfg.Name = cmp.Or(cfg.Name, "default")
	cfg.Backoff.Base = cmp.Or(cfg.Backoff.Base, time.Second)
	cfg.Backoff.Factor = cmp.Or(cfg.Backoff.Factor, 2)
	cfg.Backoff.Max = cmp.Or(cfg.Backoff.Max, 30*time.Second)
	return &Runner{
		cfg:     cfg,
		metrics: newConsumerMetrics(cfg.Metrics, cfg.Name),
		tracer:  otel.Tracer(cfg.TracerProvider, scope),
		stop:    make(chan struct{}),
	}
}

// Stop ends the retries: Handle returns the message it would try again. An
// attempt that runs goes on to its end.
func (r *Runner) Stop() {
	r.once.Do(func() { close(r.stop) })
}

// Handle runs the handler on d until it succeeds, fails for good, or the
// message has to go back to the broker, and tells what to do with d. A delivery
// the envelope rejects fails for good: it would be rejected again.
func (r *Runner) Handle(ctx context.Context, d Delivery) Verdict {
	started := time.Now()
	m, err := decode(r.cfg.Envelope, d)
	if err != nil {
		r.metrics.consumed[actionDiscard].Inc()
		r.logGivenUp(ctx, d, m, err)
		return r.giveUp(ctx, started, d, m, err)
	}
	for attempt := 1; ; attempt++ {
		act, err := r.attempt(ctx, d, m, attempt)
		if act == actionAck {
			return Done
		}
		if act == actionDiscard {
			return r.giveUp(ctx, started, d, m, err)
		}
		if !r.pause(ctx, started, attempt) {
			return Return
		}
	}
}

// decode unpacks d with env into a Message whose Headers and Topic come from
// the delivery. The message of a delivery env rejects is its raw body.
func decode(env broker.Envelope, d Delivery) (broker.Message, error) {
	m, err := env.Unmarshal(d.Body, d.Headers)
	if err != nil {
		m = broker.Message{ContentType: "application/octet-stream", Data: d.Body}
	}
	m.Headers = d.Headers
	m.Topic = d.Topic
	return m, err
}

// attempt runs the handler on m once, as a span and a record in the metrics,
// and logs its error under that span. The action tells what comes next.
func (r *Runner) attempt(ctx context.Context, d Delivery, m broker.Message, n int) (action, error) {
	ctx, span := startProcess(ctx, r.tracer, r.cfg.System, m)
	defer span.End()

	start := time.Now()
	err := safetick.Call(func() error { return r.handle(ctx, m) })
	act := r.action(ctx, err, n)
	p, panicked := errors.AsType[*safetick.PanicError](err)
	r.metrics.record(ctx, time.Since(start), act, panicked)
	otel.SetError(span, err)

	if panicked {
		r.cfg.Log.ErrorContext(ctx, "broker: handler panic recovered", r.logArgs(d, m, err,
			string(semconv.ExceptionStacktraceKey), string(p.Stack))...)
	}
	if act == actionRequeue {
		r.cfg.Log.WarnContext(ctx, "broker: message failed, will be retried",
			r.logArgs(d, m, err, "attempt", n)...)
	}
	if act == actionDiscard {
		r.logGivenUp(ctx, d, m, err, "attempt", n)
	}
	return act, err
}

// handle runs the handler on m within Timeout. The bound is the handler's
// alone: action reads the stop of the consumer from ctx, which it leaves as
// is, so an attempt that runs out is a failure, not a stop.
func (r *Runner) handle(ctx context.Context, m broker.Message) error {
	if r.cfg.Timeout <= 0 {
		return r.cfg.Handler(ctx, m)
	}
	ctx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()
	return r.cfg.Handler(ctx, m)
}

// action is the outcome of attempt n at a message. A consumer that stops
// cancels the handler, so its error says nothing about the message: the last
// attempt does not count then.
func (r *Runner) action(ctx context.Context, err error, n int) action {
	switch {
	case err == nil:
		return actionAck
	case broker.IsPermanent(err):
		return actionDiscard
	case ctx.Err() == nil && !r.stopped() && r.cfg.Backoff.Exhausted(n):
		return actionDiscard
	default:
		return actionRequeue
	}
}

// giveUp hands m to the dead-letter func until it takes the message.
func (r *Runner) giveUp(ctx context.Context, started time.Time, d Delivery, m broker.Message, cause error) Verdict {
	if r.cfg.DeadLetter == nil {
		return Discard
	}
	for attempt := 1; ; attempt++ {
		err := safetick.Call(func() error {
			return r.cfg.DeadLetter(ctx, m, cause)
		})
		if err == nil {
			return Done
		}
		if broker.IsPermanent(err) {
			r.cfg.Log.ErrorContext(ctx, "broker: dead letter failed for good, discarding the message",
				r.logArgs(d, m, err, "attempt", attempt)...)
			return Discard
		}
		r.cfg.Log.ErrorContext(ctx, "broker: dead letter failed, will be retried",
			r.logArgs(d, m, err, "attempt", attempt)...)
		if !r.pause(ctx, started, attempt) {
			return Return
		}
	}
}

// pause waits before the attempt after attempt and reports whether to make it:
// not when the consumer stops, nor when the message would be held for too long.
func (r *Runner) pause(ctx context.Context, started time.Time, attempt int) bool {
	delay := r.cfg.Backoff.NextWithRand(attempt, rand.Float64()) //nolint:gosec // jitter, not a secret
	if r.cfg.Hold > 0 && time.Since(started)+delay > r.cfg.Hold {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case <-r.stop:
		return false
	case <-time.After(delay):
		return true
	}
}

func (r *Runner) stopped() bool {
	select {
	case <-r.stop:
		return true
	default:
		return false
	}
}

// logGivenUp records the cause a message is given up on.
func (r *Runner) logGivenUp(ctx context.Context, d Delivery, m broker.Message, cause error, args ...any) {
	msg := "broker: message failed for good, discarding"
	if r.cfg.DeadLetter != nil {
		msg = "broker: message failed for good, dead-lettering"
	}
	r.cfg.Log.ErrorContext(ctx, msg, r.logArgs(d, m, cause, args...)...)
}

// logArgs are the attributes of a log record about a failed message.
func (r *Runner) logArgs(d Delivery, m broker.Message, err error, args ...any) []any {
	out := []any{consumerKey, r.cfg.Name, "message_id", m.ID, "type", m.Type, "topic", m.Topic, "err", err}
	out = append(out, args...)
	return append(out, d.LogArgs...)
}
