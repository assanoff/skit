// Package consume is the consumer core of the broker adapters (broker/kafka,
// broker/rabbitmq). A Runner decodes a delivery with the envelope of the
// consumer, runs the handler on it until it succeeds or fails for good, hands a
// message given up on to the dead-letter func, and records every attempt as a
// span and in the skit_broker_* metrics. An adapter only moves the deliveries
// of its transport and maps the Verdict onto its acks, so a handler behaves the
// same over all of them:
//
//	r := consume.New(consume.Config{...}) // once, at start
//
//	switch r.Handle(ctx, consume.Delivery{Body: d.Body, Headers: headers, Topic: topic}) {
//	case consume.Done:    // ack
//	case consume.Discard: // drop; a dead-letter exchange may take it
//	case consume.Return:  // leave it to the broker to deliver again
//	}
//
// Handle keeps the delivery while it retries, so an adapter calls Stop before
// it waits for its handlers.
package consume
