package broker_test

import (
	"context"
	"errors"
	"testing"

	"github.com/matryer/is"

	"github.com/assanoff/skit/broker"
)

// publisherFunc is a broker.Publisher of one function.
type publisherFunc func(ctx context.Context, m broker.Message) error

func (f publisherFunc) Publish(ctx context.Context, m broker.Message) error {
	return f(ctx, m)
}

// The dead letter is the message itself under another topic, with the topic it
// came from and its error in the headers; the secrets of the error are masked.
func TestDeadLetterTo(t *testing.T) {
	is := is.New(t)
	var got broker.Message
	pub := publisherFunc(func(_ context.Context, m broker.Message) error {
		got = m
		return nil
	})
	m := broker.Message{
		ID: "1", Type: "order.paid", Source: "shop", Topic: "orders",
		Data: []byte(`{}`), Headers: map[string]string{"traceparent": "00-abc"},
	}

	err := broker.DeadLetterTo(pub, "orders.dead")(t.Context(), m, errors.New("dial: password=hunter2"))

	is.NoErr(err)
	want := m
	want.Topic = "orders.dead"
	want.Headers = map[string]string{
		"traceparent":                "00-abc",
		broker.DeadLetterTopicHeader: "orders",
		broker.DeadLetterErrorHeader: "dial: password=***",
	}
	is.Equal(got, want)
	is.Equal(len(m.Headers), 1) // the headers of the consumed message are its own
}

// A delivery the envelope rejected has no type; CloudEvents needs one.
func TestDeadLetterToMalformed(t *testing.T) {
	is := is.New(t)
	var got broker.Message
	pub := publisherFunc(func(_ context.Context, m broker.Message) error {
		got = m
		return nil
	})
	raw := broker.Message{ContentType: "application/octet-stream", Data: []byte("{bad"), Topic: "orders"}

	is.NoErr(broker.DeadLetterTo(pub, "orders.dead")(t.Context(), raw, errors.New("not a cloudevent")))

	is.Equal(got.Type, broker.MalformedType)
	_, _, err := broker.CloudEvents{}.Marshal(got)
	is.NoErr(err) // the raw body travels as base64
}

// The error of the publisher keeps its Permanent mark: it decides whether the
// consumer tries the dead letter again.
func TestDeadLetterToError(t *testing.T) {
	is := is.New(t)
	for _, tt := range []struct {
		err       error
		permanent bool
	}{
		{errors.New("broker is down"), false},
		{broker.Permanent(errors.New("too large")), true},
	} {
		pub := publisherFunc(func(context.Context, broker.Message) error {
			return tt.err
		})
		err := broker.DeadLetterTo(pub, "orders.dead")(t.Context(), broker.Message{Type: "x"}, errors.New("bad"))
		is.True(errors.Is(err, tt.err))
		is.Equal(broker.IsPermanent(err), tt.permanent)
	}
}
