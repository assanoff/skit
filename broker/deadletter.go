package broker

import (
	"cmp"
	"context"
	"fmt"
	"maps"

	"github.com/assanoff/skit/errs"
)

// The headers DeadLetterTo adds to a message.
const (
	// DeadLetterTopicHeader holds the topic the message was consumed from.
	DeadLetterTopicHeader = "dead-letter-topic"
	// DeadLetterErrorHeader holds the error the message failed with.
	DeadLetterErrorHeader = "dead-letter-error"
)

// MalformedType is the Type DeadLetterTo gives a delivery the envelope of the
// consumer rejected: what it carries is unknown.
const MalformedType = "broker.malformed"

// DeadLetterFunc takes a message its consumer gives up on, with the cause: an
// error the handler marked by Permanent, the last error of a message out of
// attempts, or the error of the envelope that rejected the delivery. Such a
// delivery comes as a Message of its raw body and headers, with no ID and no
// Type.
//
// A nil error means the message is stored and the consumer may drop it. Any
// other error keeps the message: the consumer calls the func again after a
// pause. An error marked by Permanent ends that: the message is discarded, as
// it is without a DeadLetterFunc.
type DeadLetterFunc func(ctx context.Context, m Message, cause error) error

// DeadLetterTo returns a DeadLetterFunc that publishes the message to topic
// with the headers DeadLetterTopicHeader and DeadLetterErrorHeader. The secrets
// errs.Sanitize knows are masked in the error. The message keeps its ID, data
// and trace context, so it can be published again once the cause is fixed:
//
//	kafka.WithDeadLetter(broker.DeadLetterTo(pub, "orders.billing.dead"))
//
// Give every consumer a topic of its own: the message does not name the
// consumer it failed in.
func DeadLetterTo(pub Publisher, topic string) DeadLetterFunc {
	return func(ctx context.Context, m Message, cause error) error {
		headers := make(map[string]string, len(m.Headers)+2)
		maps.Copy(headers, m.Headers)
		headers[DeadLetterTopicHeader] = m.Topic
		headers[DeadLetterErrorHeader] = errs.Sanitize(cause.Error())
		m.Headers = headers
		m.Topic = topic
		m.Type = cmp.Or(m.Type, MalformedType)
		if err := pub.Publish(ctx, m); err != nil {
			return fmt.Errorf("broker: dead letter to %s: %w", topic, err)
		}
		return nil
	}
}
