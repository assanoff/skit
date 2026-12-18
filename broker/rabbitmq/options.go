package rabbitmq

import (
	"time"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/retry"
)

// PublisherOption customizes a Publisher.
type PublisherOption interface {
	applyPublisher(p *Publisher)
}

// ConsumerOption customizes a Consumer.
type ConsumerOption interface {
	applyConsumer(c *Consumer)
}

// publisherFunc is a PublisherOption of one function.
type publisherFunc func(p *Publisher)

func (f publisherFunc) applyPublisher(p *Publisher) { f(p) }

// consumerFunc is a ConsumerOption of one function.
type consumerFunc func(c *Consumer)

func (f consumerFunc) applyConsumer(c *Consumer) { f(c) }

// EnvelopeOption sets the envelope of a Publisher or a Consumer: it is a
// PublisherOption and a ConsumerOption at once.
type EnvelopeOption struct{ e broker.Envelope }

// WithEnvelope sets how messages are packed for the wire; the publisher and
// the consumers of one stream take the same envelope. The default is
// broker.CloudEvents{}; a nil envelope keeps it.
func WithEnvelope(e broker.Envelope) EnvelopeOption {
	return EnvelopeOption{e: e}
}

func (o EnvelopeOption) applyPublisher(p *Publisher) {
	if o.e != nil {
		p.env = o.e
	}
}

func (o EnvelopeOption) applyConsumer(c *Consumer) {
	if o.e != nil {
		c.run.Envelope = o.e
	}
}

// WithBackoff sets the pause before the handler runs again on a message it
// failed; a zero field keeps its default: Base 1s, Factor 2, Max 30s.
// MaxAttempts 0, the default, retries without limit. A positive MaxAttempts
// gives the message up at that many failed attempts, as an error marked by
// broker.Permanent does at once.
//
// The consumer holds a message for 15 minutes at most, then requeues it and
// its attempts start over: choose a MaxAttempts whose pauses, and attempts
// (up to WithTimeout each), fit in that time.
func WithBackoff(b retry.Backoff) ConsumerOption {
	return consumerFunc(func(c *Consumer) {
		c.run.Backoff = b
	})
}

// WithTimeout bounds every attempt of the handler at a message: its context
// ends after d, and an attempt that ends so fails as any other and counts
// towards the MaxAttempts of WithBackoff. The handler must watch its context;
// one that does not runs on. 0, the default, sets no bound.
//
// A d above 10 minutes is taken as 10. RabbitMQ closes the channel of a
// consumer that keeps a delivery for 30 minutes (consumer_timeout), and the
// consumer starts no attempt after 15 minutes of retries: an attempt so ends
// 5 minutes before, in time for the dead letter and the ack. The messages
// that wait in the prefetch meanwhile may still run out of time in a long
// outage (see the package doc).
//
// The attempts of a hung handler take d each out of those 15 minutes: when
// MaxAttempts of them and the pauses do not fit, the message is requeued
// before its last attempt and never reaches the dead letter. With d of 10
// minutes, a message gets two attempts per hold.
func WithTimeout(d time.Duration) ConsumerOption {
	return consumerFunc(func(c *Consumer) {
		c.run.Timeout = min(d, maxTimeout)
	})
}

// WithDeadLetter sets what takes the messages the consumer gives up on, such as
// broker.DeadLetterTo. Without it, or with nil, such a delivery is rejected
// (nack without requeue): a dead-letter exchange of the queue receives it,
// without the error it failed with, and with no such exchange it is lost.
func WithDeadLetter(fn broker.DeadLetterFunc) ConsumerOption {
	return consumerFunc(func(c *Consumer) {
		c.run.DeadLetter = fn
	})
}
