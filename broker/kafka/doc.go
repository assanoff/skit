// Package kafka is the Apache Kafka adapter for the skit broker abstraction. It
// implements broker.Publisher and a worker.Runnable consumer over
// github.com/segmentio/kafka-go, packing messages with a broker.Envelope —
// CloudEvents v1.0 structured-mode JSON by default — like the rabbitmq adapter,
// so application code depends only on broker.Message / Handler / Publisher
// and never on the concrete transport.
//
// Delivery is at least once: the offset of a record is committed after its
// handler succeeds.
//
// # Connection
//
// By default the clients connect in plain text and without a login. Config.TLS
// encrypts the connections and checks the brokers, and Config.SASL logs in:
//
//	cfg := kafka.Config{
//	    Brokers: []string{"kafka-1.example.com:9093"},
//	    TLS:     &tls.Config{},
//	    SASL:    kafka.SCRAMSHA512(user, password),
//	}
//
// An empty tls.Config trusts the CAs of the system. Set RootCAs for brokers
// with a certificate of a private CA, and Certificates for brokers that ask the
// client for one.
//
// The mechanism is the one the cluster has on: Plain, SCRAMSHA256 or
// SCRAMSHA512. PLAIN sends the password as it is, so it needs TLS.
//
// NewPublisher and NewConsumer do not connect. A wrong password or an unknown
// CA fails the first Publish; a consumer logs it as an error and tries again,
// without end.
//
// # Failed messages
//
// A failed message is retried in place (see broker): Kafka has no requeue of
// one message, and the records of its partition behind it wait, so their order
// holds. The other partitions of the consumer wait too when one reader has them
// all: raise Concurrency. WithBackoff sets the pauses and the limit of
// attempts; by default there is none, and nothing is lost. WithTimeout bounds
// one attempt: a hung handler fails and is retried, with a log record and a
// metric of each attempt; the partition moves on once the message is given up
// at MaxAttempts.
//
// Kafka has no dead letters of its own. A message the consumer gives up on — a
// broker.Permanent error, a message out of attempts, a record the envelope
// rejects — goes to WithDeadLetter; without it the record is committed with an
// error in the log, and the group never sees it again:
//
//	cons, err := kafka.NewConsumer(log, cfg, kafka.ConsumerConfig{
//	    Topic: "orders", Group: "billing",
//	}, h, kafka.WithDeadLetter(broker.DeadLetterTo(pub, "orders.billing.dead")))
//
// # Partition key
//
// By default a record has no key, and the records of a topic spread over its
// partitions round-robin. WithPartitionKey derives a key from the whole message
// — usually the id of the aggregate, read from Data — and the records of one
// key go to one partition, in the order they are written:
//
//	pub, err := kafka.NewPublisher(cfg, kafka.PublisherConfig{Source: "myapp"},
//	    kafka.WithPartitionKey(func(m broker.Message) (string, error) {
//	        var v struct{ ID string `json:"id"` }
//	        if err := json.Unmarshal(m.Data, &v); err != nil {
//	            return "", broker.Permanent(err) // this message has no key
//	        }
//	        return v.ID, nil
//	    }))
//
// An error of the function fails the publish as it is: the queue of events
// retries the event, as it does for a broker that is down, and dead-letters it
// at once only for a broker.Permanent error. Wrap the error when the message
// itself has no key and never will; leave it as it is when the function may
// be wrong, so the events wait for a fixed one instead of failing.
//
// The order is best effort: the queue retries a failed event later, and the
// next events of its aggregate go ahead of it meanwhile.
//
// # Tracing
//
// Every publish is a span "send <topic>" with messaging.system kafka and the
// message key; a message without a trace context in its headers gets the
// PRODUCER span as its creation context, one that carries it is sent under a
// CLIENT child of it. A consumer records every attempt at a record as a
// CONSUMER span "process <topic>" in the trace the message was created in and
// in skit_broker_* (see broker).
//
// # Envelope
//
// WithEnvelope sets the broker.Envelope of a publisher and of a consumer, the
// same on both sides of a stream; the headers of the envelope, content-type
// among them, travel as record headers.
//
// # Config
//
//   - Config: Brokers, the bootstrap list; the publisher and every reader of a
//     consumer dial them on their own. TLS (nil → plain text) and SASL (the
//     zero value → no login) secure the connections.
//   - Publisher: NewPublisher(cfg, PublisherConfig, opts...). PublisherConfig
//     fields: Source (required; the CloudEvents source stamped on messages
//     that carry none), TracerProvider (nil → the global provider). Options:
//     WithPartitionKey, WithoutTopicCreation, WithEnvelope.
//   - Consumer: NewConsumer(log, cfg, ConsumerConfig, handler, opts...).
//     Options: WithBackoff, WithTimeout, WithDeadLetter, WithEnvelope.
//     ConsumerConfig fields: Topic and Group (required), Concurrency (readers
//     in the group, default 1), Name (default Group), Metrics (the
//     skit_broker_* registry; nil — off), TracerProvider (nil → the global
//     provider).
package kafka
