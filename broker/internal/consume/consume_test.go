package consume_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/matryer/is"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/broker/internal/consume"
	"github.com/assanoff/skit/retry"
)

var errDown = errors.New("db is down")

// config returns the config of a consumer of h that logs nothing.
func config(h broker.Handler) consume.Config {
	return consume.Config{
		Log:      slog.New(slog.DiscardHandler),
		Name:     "orders",
		Envelope: broker.CloudEvents{},
		Handler:  h,
	}
}

// delivery returns a CloudEvents delivery of a message of type typ.
func delivery(t *testing.T, typ string) consume.Delivery {
	t.Helper()
	m := broker.Message{ID: "1", Type: typ, Source: "test", Data: []byte(`{}`)}
	body, headers, err := broker.CloudEvents{}.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return consume.Delivery{Body: body, Headers: headers}
}

// failures returns a handler that fails with errs one by one, then succeeds, and
// the times it ran at.
func failures(errs ...error) (broker.Handler, *[]time.Time) {
	var ran []time.Time
	return func(context.Context, broker.Message) error {
		ran = append(ran, time.Now())
		if len(ran) > len(errs) {
			return nil
		}
		return errs[len(ran)-1]
	}, &ran
}

// pauses returns the time between the runs.
func pauses(ran []time.Time) []time.Duration {
	var out []time.Duration
	for i := 1; i < len(ran); i++ {
		out = append(out, ran[i].Sub(ran[i-1]))
	}
	return out
}

// The message carries the topic and every header of the delivery.
func TestHandleDecodesDelivery(t *testing.T) {
	is := is.New(t)
	d := delivery(t, "widget.created")
	d.Headers["traceparent"] = "00-abc"
	d.Topic = "widgets"
	var seen broker.Message
	r := consume.New(config(func(_ context.Context, m broker.Message) error {
		seen = m
		return nil
	}))

	is.Equal(r.Handle(t.Context(), d), consume.Done)
	is.Equal(seen.Type, "widget.created")
	is.Equal(seen.Topic, "widgets")
	is.Equal(seen.Headers, d.Headers) // content-type and traceparent
}

// A failed message is retried in place for as long as it fails: the pause
// doubles up to its maximum, and an outage of any length loses nothing.
func TestHandleRetriesWithoutLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		is := is.New(t)
		errs := make([]error, 1000)
		for i := range errs {
			errs[i] = errDown
		}
		h, ran := failures(errs...)

		is.Equal(consume.New(config(h)).Handle(t.Context(), delivery(t, "order.paid")), consume.Done)

		is.Equal(len(*ran), 1001)
		got := pauses(*ran)
		s := time.Second
		is.Equal(got[:7], []time.Duration{s, 2 * s, 4 * s, 8 * s, 16 * s, 30 * s, 30 * s})
		is.Equal(got[999], 30*s)
	})
}

// A panic is a failure like any other: a fixed handler gets the message.
func TestHandleRetriesPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		is := is.New(t)
		ran := 0
		r := consume.New(config(func(context.Context, broker.Message) error {
			ran++
			if ran == 1 {
				panic("boom")
			}
			return nil
		}))
		is.Equal(r.Handle(t.Context(), delivery(t, "order.paid")), consume.Done)
		is.Equal(ran, 2)
	})
}

// letter is a message the dead-letter func got.
type letter struct {
	msg   broker.Message
	cause error
}

// A message given up on goes to the dead-letter func with its cause: at once
// for a Permanent error, at the last attempt for any other.
func TestHandleGivesUp(t *testing.T) {
	permanent := fmt.Errorf("order: %w", broker.Permanent(errors.New("no such order")))
	for _, tt := range []struct {
		name     string
		attempts int
		fails    []error
		ran      int
	}{
		{"permanent", 0, []error{permanent}, 1},
		{"permanent after a retry", 0, []error{errDown, permanent}, 2},
		{"out of attempts", 3, []error{errDown, errDown, errDown, errDown}, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				is := is.New(t)
				h, ran := failures(tt.fails...)
				cfg := config(h)
				cfg.Backoff.MaxAttempts = tt.attempts
				is.Equal(consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid")), consume.Discard)
				is.Equal(len(*ran), tt.ran)

				var dead []letter
				h, _ = failures(tt.fails...)
				cfg.Handler = h
				cfg.DeadLetter = func(_ context.Context, m broker.Message, cause error) error {
					dead = append(dead, letter{m, cause})
					return nil
				}
				is.Equal(consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid")), consume.Done)
				is.Equal(len(dead), 1)
				is.Equal(dead[0].msg.ID, "1")
				is.Equal(dead[0].cause, tt.fails[tt.ran-1])
			})
		})
	}
}

// A delivery the envelope rejects never reaches the handler; the dead-letter
// func gets its raw body and headers.
func TestHandleMalformed(t *testing.T) {
	is := is.New(t)
	h, ran := failures()
	cfg := config(h)
	d := consume.Delivery{
		Body: []byte("{not-cloudevents"), Headers: map[string]string{"x": "y"}, Topic: "orders",
	}
	is.Equal(consume.New(cfg).Handle(t.Context(), d), consume.Discard)

	var dead []letter
	cfg.DeadLetter = func(_ context.Context, m broker.Message, cause error) error {
		dead = append(dead, letter{m, cause})
		return nil
	}
	is.Equal(consume.New(cfg).Handle(t.Context(), d), consume.Done)
	is.Equal(len(*ran), 0)
	is.Equal(len(dead), 1)
	is.True(dead[0].cause != nil)
	is.Equal(dead[0].msg, broker.Message{
		ContentType: "application/octet-stream", Data: d.Body, Headers: d.Headers, Topic: "orders",
	})
}

// A dead-letter func that fails keeps the message: it is called again, the
// handler is not. Only its Permanent error discards the message.
func TestHandleDeadLetterFails(t *testing.T) {
	for _, tt := range []struct {
		name  string
		fails []error
		want  consume.Verdict
		calls int
	}{
		{"the broker is down", []error{errDown, errDown}, consume.Done, 3},
		{"too large", []error{broker.Permanent(errors.New("too large"))}, consume.Discard, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				is := is.New(t)
				h, ran := failures(broker.Permanent(errors.New("bad")))
				cfg := config(h)
				store, calls := failures(tt.fails...)
				cfg.DeadLetter = func(ctx context.Context, m broker.Message, _ error) error {
					return store(ctx, m)
				}
				is.Equal(consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid")), tt.want)
				is.Equal(len(*ran), 1)
				is.Equal(len(*calls), tt.calls)
			})
		})
	}
}

// A message is not held over Hold: it goes back to the broker.
func TestHandleReturnsHeldMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		is := is.New(t)
		h, ran := failures(errDown, errDown, errDown, errDown, errDown)
		cfg := config(h)
		cfg.Hold = 10 * time.Second
		start := time.Now()

		is.Equal(consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid")), consume.Return)
		is.Equal(time.Since(start), 7*time.Second) // 1 + 2 + 4; the next pause is 8s
		is.Equal(len(*ran), 4)
	})
}

// A consumer that stops returns the message it would retry at once, with a
// canceled context and after Stop alike.
func TestHandleStops(t *testing.T) {
	for _, tt := range []struct {
		name string
		stop func(r *consume.Runner, cancel context.CancelFunc)
	}{
		{"context canceled", func(_ *consume.Runner, cancel context.CancelFunc) {
			cancel()
		}},
		{"Stop", func(r *consume.Runner, _ context.CancelFunc) {
			r.Stop()
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				is := is.New(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				h, ran := failures(errDown, errDown, errDown)
				cfg := config(h)
				cfg.Backoff = retry.Backoff{Base: time.Hour, Max: time.Hour}
				r := consume.New(cfg)
				got := make(chan consume.Verdict, 1)
				start := time.Now()
				go func() { got <- r.Handle(ctx, delivery(t, "order.paid")) }()

				synctest.Wait() // the handler failed, the pause is on
				tt.stop(r, cancel)
				is.Equal(<-got, consume.Return)
				is.Equal(len(*ran), 1)
				is.Equal(time.Since(start), time.Duration(0))
			})
		})
	}
}

// Timeout bounds one attempt: the handler sees its context end, and the attempt
// counts as failed, so the message is given up at MaxAttempts as on any other
// failure.
func TestHandleTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		is := is.New(t)
		var waited []time.Duration
		cfg := config(func(ctx context.Context, _ broker.Message) error {
			start := time.Now()
			<-ctx.Done()
			waited = append(waited, time.Since(start))
			return ctx.Err()
		})
		cfg.Timeout = 5 * time.Second
		cfg.Backoff.MaxAttempts = 2
		is.Equal(consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid")), consume.Discard)
		is.Equal(waited, []time.Duration{5 * time.Second, 5 * time.Second})
	})
}

// Timeout bounds the attempts of the handler alone: the pauses and their Hold
// stay as they are, so a handler that fails at once is paused before it runs
// again, with a Timeout above Hold and with a negative one alike.
func TestHandleHoldIgnoresTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{time.Hour, -time.Hour} {
		t.Run(timeout.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				is := is.New(t)
				h, ran := failures(errDown, errDown, errDown, errDown, errDown)
				cfg := config(h)
				cfg.Hold = 10 * time.Second
				cfg.Timeout = timeout
				start := time.Now()

				is.Equal(consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid")), consume.Return)
				is.Equal(time.Since(start), 7*time.Second) // 1 + 2 + 4, as without Timeout
				is.Equal(len(*ran), 4)
			})
		})
	}
}

// The dead letter of a message is retried within Hold whatever the Timeout of
// the handler, which does not bound it.
func TestHandleDeadLetterRetriesWithTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		is := is.New(t)
		h, _ := failures(broker.Permanent(errors.New("bad")))
		cfg := config(h)
		cfg.Hold = 10 * time.Second
		cfg.Timeout = time.Hour
		store, calls := failures(errDown)
		cfg.DeadLetter = func(ctx context.Context, m broker.Message, _ error) error {
			return store(ctx, m)
		}
		is.Equal(consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid")), consume.Done)
		is.Equal(len(*calls), 2)
	})
}

// Without Timeout the handler gets the context of the consumer, with no
// deadline of its own.
func TestHandleWithoutTimeout(t *testing.T) {
	is := is.New(t)
	deadline := true
	cfg := config(func(ctx context.Context, _ broker.Message) error {
		_, deadline = ctx.Deadline()
		return nil
	})
	is.Equal(consume.New(cfg).Handle(t.Context(), delivery(t, "order.paid")), consume.Done)
	is.True(!deadline)
}

// The last attempt of a consumer that stops does not give the message up: its
// handler failed on the canceled context.
func TestHandleStopIsNotAnAttempt(t *testing.T) {
	is := is.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	cfg := config(func(ctx context.Context, _ broker.Message) error {
		cancel()
		return ctx.Err()
	})
	cfg.Backoff.MaxAttempts = 1
	is.Equal(consume.New(cfg).Handle(ctx, delivery(t, "order.paid")), consume.Return)
}

// The log tells the cause of every failure, the attempt, and where the record
// is.
func TestHandleLogsCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		is := is.New(t)
		var buf bytes.Buffer
		h, _ := failures(errDown, broker.Permanent(errors.New("no such order")))
		cfg := config(h)
		cfg.Log = slog.New(slog.NewTextHandler(&buf, nil))
		d := delivery(t, "order.paid")
		d.LogArgs = []any{"offset", 42}

		consume.New(cfg).Handle(t.Context(), d)

		lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
		is.Equal(len(lines), 2)
		for i, want := range []string{
			`level=WARN msg="broker: message failed, will be retried" consumer=orders message_id=1 ` +
				`type=order.paid topic="" err="db is down" attempt=1 offset=42`,
			`level=ERROR msg="broker: message failed for good, discarding" consumer=orders message_id=1 ` +
				`type=order.paid topic="" err="no such order" attempt=2 offset=42`,
		} {
			is.True(strings.HasSuffix(lines[i], want)) // the record without its time
		}
	})
}
