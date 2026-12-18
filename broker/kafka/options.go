package kafka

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
// MaxAttempts 0, the default, retries without limit: the partition waits for
// the message, and nothing is lost. A positive MaxAttempts gives the message up
// at that many failed attempts, as an error marked by broker.Permanent does at
// once.
func WithBackoff(b retry.Backoff) ConsumerOption {
	return consumerFunc(func(c *Consumer) {
		c.run.Backoff = b
	})
}

// WithTimeout bounds every attempt of the handler at a message: its context
// ends after d, and an attempt that ends so fails as any other and counts
// towards the MaxAttempts of WithBackoff. The handler must watch its context;
// one that does not runs on. 0, the default, sets no bound.
func WithTimeout(d time.Duration) ConsumerOption {
	return consumerFunc(func(c *Consumer) {
		c.run.Timeout = d
	})
}

// WithDeadLetter sets what takes the messages the consumer gives up on, usually
// broker.DeadLetterTo. Without it, or with nil, such a record is committed with
// an error in the log: it is lost for the group.
func WithDeadLetter(fn broker.DeadLetterFunc) ConsumerOption {
	return consumerFunc(func(c *Consumer) {
		c.run.DeadLetter = fn
	})
}
