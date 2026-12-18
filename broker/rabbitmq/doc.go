// Package rabbitmq implements the broker abstraction over RabbitMQ.
//
// It is the concrete adapter for the broker package, built on
// github.com/wagslane/go-rabbitmq (automatic reconnection and publisher confirms
// on top of amqp091). It provides a connection manager (Conn via Dial), a
// confirm-mode Publisher (broker.Publisher) that sends the body of its envelope
// (broker.CloudEvents by default) with persistent delivery, and a Consumer
// (worker.Runnable) that unpacks deliveries back into broker.Messages and
// dispatches them to a broker.Handler, recording each as a span and in the
// metrics.
//
// A single Conn transparently reconnects and is shared by every publisher and
// consumer in the process.
//
// # Usage
//
// Wire a publisher and a consumer against one connection:
//
//	conn, err := rabbitmq.Dial(rabbitmq.Config{
//	    User: "guest", Password: "guest", Host: "localhost", Port: "5672",
//	})
//	if err != nil { /* ... */ }
//	defer conn.Close()
//
//	pub, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{
//	    Source:         "myapp",
//	    TracerProvider: tp,
//	})
//	if err != nil { /* ... */ }
//	defer pub.Close()
//	err = pub.Publish(ctx, broker.Message{
//	    Type:        "widget.created", // → routing key
//	    ContentType: "application/json",
//	    Data:        []byte(`{"id":"w-1"}`),
//	    Topic:       "widgets", // → exchange
//	})
//
//	cons, err := rabbitmq.NewConsumer(log, conn, rabbitmq.ConsumerConfig{
//	    Queue:          "widgets.worker",
//	    Exchange:       "widgets",
//	    RoutingKeys:    []string{"widget.created"},
//	    Metrics:        reg,
//	    TracerProvider: tp,
//	}, func(ctx context.Context, m broker.Message) error {
//	    // ... process m ...
//	    return nil
//	})
//	if err != nil { /* ... */ }
//	group.Add(cons) // a worker.Runnable; Start blocks until ctx is canceled
//
// # Connection
//
// By default Dial connects in plain text to the virtual host "/". Config.TLS
// encrypts the connection and checks the server, and Config.VHost names another
// virtual host:
//
//	conn, err := rabbitmq.Dial(rabbitmq.Config{
//	    User: user, Password: password, Host: "rabbit.example.com",
//	    VHost: "orders",
//	    TLS:   &tls.Config{},
//	})
//
// An empty tls.Config trusts the CAs of the system. Set RootCAs for a server
// with a certificate of a private CA, and Certificates for a server that asks
// the client for one; the login is the user and the password in any case.
//
// # Failed messages
//
// A failed message is retried in place (see broker), not requeued: a requeue
// would bring it back at once, again and again. It takes one handler goroutine
// meanwhile; raise Concurrency for the others to go on. WithBackoff sets the
// pauses and the limit of attempts; by default there is none. WithTimeout
// bounds one attempt, at 10 minutes at most.
//
// RabbitMQ closes the channel of a consumer that keeps a delivery without an
// ack for 30 minutes (consumer_timeout), so the consumer requeues a message it
// has retried for 15 minutes, and its attempts start over. In a longer outage
// the server may still close the channel, with the messages that wait in the
// prefetch of the consumer; the consumer reconnects, and those messages are
// delivered again.
//
// A message the consumer gives up on goes to WithDeadLetter. Without it the
// delivery is rejected (nack without requeue), and the dead-letter exchange of
// the queue receives it. That exchange is set on the server, by a policy:
//
//	rabbitmqctl set_policy dead '^orders\.' '{"dead-letter-exchange":"orders.dead"}'
//
// The broker keeps the message but not the error; WithDeadLetter with
// broker.DeadLetterTo keeps both. With neither, the message is lost and only
// the log has its error.
//
// # Routing key
//
// A message goes to the exchange Message.Topic under the routing key
// Message.Type, so a queue binds to the event types it consumes, as above.
// WithRoutingKey derives the key from the whole message instead — say, to
// publish into a queue of another system bound to a key of its own:
//
//	pub, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{Source: "myapp"},
//	    rabbitmq.WithRoutingKey(func(m broker.Message) string {
//	        return "legacy." + m.Type
//	    }))
//
// A key of "" fails the publish with an error that is not broker.Permanent: the
// function is wrong, not the message, so the queue of events retries the event
// until a fixed function ships. Publishes are not mandatory: the broker drops a
// message that no binding matches without an error, so the event types are
// part of the contract of the bindings.
//
// A Topic of DefaultExchange ("amq.default", the name the management API of
// RabbitMQ gives it) sends a message to the default exchange: it goes straight
// to the queue its routing key names, without a binding. Delivered from there,
// the message has an empty Topic.
//
// A consumer puts the routing key of a delivery in Message.Headers under
// RoutingKeyHeader. A publisher derives its own key and sends that header on
// as an AMQP header.
//
// # Envelope
//
// WithEnvelope sets the broker.Envelope of a publisher and of a consumer, the
// same on both sides of a stream. The header content-type of the envelope
// travels in the AMQP content_type property and comes back to the consumer as
// that header; every other header goes in the AMQP headers.
//
// # Tracing
//
// Every publish is a span "send <exchange>" with messaging.system rabbitmq and
// the routing key. A message without a trace context in its headers gets the
// PRODUCER span as its creation context, written into the AMQP headers; a
// message that carries one — outbox.Handler sends the context the event was
// created in — is sent under a CLIENT child of it. The consumer records every
// message as a CONSUMER span "process <exchange>" in the trace the message was
// created in (see broker).
//
// # Config
//
//   - Config: connection settings User, Password, Host, Port (default 5672,
//     with TLS 5671), VHost (default "/") and TLS (nil → plain text).
//   - Publisher: NewPublisher(conn, PublisherConfig, opts...); runs in
//     confirm mode for at-least-once delivery. PublisherConfig fields: Source
//     (required; the CloudEvents source stamped on messages that carry none),
//     TracerProvider (nil → the global provider). Options: WithRoutingKey,
//     WithEnvelope.
//   - Consumer: NewConsumer(log, conn, ConsumerConfig, handler, opts...).
//     Options: WithBackoff, WithTimeout, WithDeadLetter, WithEnvelope.
//     ConsumerConfig fields: Queue (required), Exchange (declared as a durable
//     exchange of ExchangeKind), ExchangeKind (topic by default; direct,
//     fanout, headers), RoutingKeys (default ["#"] when Exchange is set),
//     Concurrency (default 1), Name (default Queue), Metrics (the skit_broker_*
//     registry; nil — off), TracerProvider (nil → the global provider).
package rabbitmq
