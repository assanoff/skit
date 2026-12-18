package rabbitmq

import (
	"testing"
	"time"

	"github.com/matryer/is"
	amqp "github.com/rabbitmq/amqp091-go"
	rmq "github.com/wagslane/go-rabbitmq"

	"github.com/assanoff/skit/broker/internal/consume"
)

// WithTimeout reaches the runner, which bounds every attempt of the handler
// with it (see the tests of consume), at 10 minutes at most: an attempt starts
// within the 15 minutes of the hold, so it ends 5 minutes before the
// consumer_timeout of RabbitMQ, in time for the dead letter and the ack.
func TestWithTimeout(t *testing.T) {
	is := is.New(t)
	for d, want := range map[time.Duration]time.Duration{
		time.Minute:      time.Minute,
		15 * time.Minute: 10 * time.Minute,
		20 * time.Minute: 10 * time.Minute,
	} {
		var c Consumer
		WithTimeout(d).applyConsumer(&c)
		is.Equal(c.run.Timeout, want)
	}
}

func TestToAction(t *testing.T) {
	is := is.New(t)
	is.Equal(toAction(consume.Done), rmq.Ack)
	is.Equal(toAction(consume.Return), rmq.NackRequeue)
	is.Equal(toAction(consume.Discard), rmq.NackDiscard)
}

// The headers of a delivery are its string header values, its content type,
// under content-type, and its routing key, under routing-key.
func TestHeaders(t *testing.T) {
	is := is.New(t)
	is.Equal(headers(nil, "", ""), map[string]string(nil))
	got := headers(amqp.Table{"traceparent": "00-abc", "x-retries": int32(2)}, "application/json", "widget.created")
	is.Equal(got, map[string]string{
		"traceparent":  "00-abc", // non-strings are dropped
		"content-type": "application/json",
		"routing-key":  "widget.created",
	})
}

// The content type of the wire headers goes in the content_type property, not
// in the header table.
func TestAMQPHeaders(t *testing.T) {
	is := is.New(t)
	table, contentType := amqpHeaders(map[string]string{
		"traceparent":  "00-abc",
		"content-type": "application/cloudevents+json",
	})
	is.Equal(table, rmq.Table{"traceparent": "00-abc"})
	is.Equal(contentType, "application/cloudevents+json")
}
