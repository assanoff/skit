package rabbitmq

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	amqp "github.com/rabbitmq/amqp091-go"
	rmq "github.com/wagslane/go-rabbitmq"
	"go.opentelemetry.io/otel/trace"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/broker/internal/consume"
)

// RoutingKeyHeader is the header a Consumer puts the routing key of a delivery
// in. A publisher derives a key of its own (WithRoutingKey) and sends this
// header on as an AMQP header, like any other header of the message.
const RoutingKeyHeader = "routing-key"

// maxHold is how long a consumer retries a message before it requeues it.
// RabbitMQ closes the channel of a consumer that keeps a delivery without an
// ack for 30 minutes (consumer_timeout), so the message goes back well before.
const maxHold = 15 * time.Minute

// maxTimeout bounds WithTimeout: an attempt starts within maxHold, so it ends
// 5 minutes before the consumer_timeout of RabbitMQ, in time for the dead
// letter and the ack.
const maxTimeout = 10 * time.Minute

// ConsumerConfig configures a Consumer.
type ConsumerConfig struct {
	// Queue is the queue to consume from (declared durable unless it already
	// exists). Required.
	Queue string
	// Exchange to bind the queue to. When set, the exchange is declared as a
	// durable exchange of ExchangeKind and the queue is bound with RoutingKeys.
	Exchange string
	// ExchangeKind is the kind of the exchange: topic (default), direct,
	// fanout or headers.
	ExchangeKind string
	// RoutingKeys bind the queue to the exchange (default ["#"] when Exchange
	// is set but no keys are given).
	RoutingKeys []string
	// Concurrency is the number of handler goroutines (default 1).
	Concurrency int
	// Name identifies the consumer in the supervisor, logs and metrics and as
	// the AMQP consumer tag (default Queue).
	Name string
	// Metrics is the registry for the skit_broker_* consumer metrics; nil —
	// metrics off.
	Metrics prometheus.Registerer
	// TracerProvider records the consumer span of every message; nil → the
	// global provider.
	TracerProvider trace.TracerProvider
}

// Consumer consumes messages from RabbitMQ, unpacks them with its envelope and
// dispatches them to a broker.Handler. It implements worker.Runnable: Start
// blocks until the context is canceled (or Stop is called), then drains.
type Consumer struct {
	log    *slog.Logger
	cfg    ConsumerConfig
	run    consume.Config // what the options set; the runner is built of it
	runner *consume.Runner
	rc     *rmq.Consumer
	once   sync.Once
}

// NewConsumer builds a Consumer of h. The error of h decides what happens to a
// message (see broker.Handler): a failed one is retried in place, and its
// handler goroutine waits (WithBackoff); one given up on goes to the dead
// letters (WithDeadLetter). Every attempt of h at a message is a consumer span
// in the trace the message was created in and, with cfg.Metrics, a record in
// skit_broker_*. The envelope is broker.CloudEvents{} unless WithEnvelope sets
// another.
//
// Start declares the topology (exchange, queue, bindings) and consumes; until
// then a message published to the exchange has no queue to land in. Register
// the Consumer on a worker.Group like any other Runnable.
func NewConsumer(log *slog.Logger, conn *Conn, cfg ConsumerConfig, h broker.Handler, opts ...ConsumerOption) (*Consumer, error) {
	if cfg.Queue == "" {
		return nil, errors.New("rabbitmq: new consumer: queue is required")
	}
	cfg.Name = cmp.Or(cfg.Name, cfg.Queue)
	cfg.Concurrency = max(cfg.Concurrency, 1)

	rmqOpts := []func(*rmq.ConsumerOptions){
		rmq.WithConsumerOptionsConsumerName(cfg.Name),
		rmq.WithConsumerOptionsQueueDurable,
		rmq.WithConsumerOptionsConcurrency(cfg.Concurrency),
	}
	if cfg.Exchange != "" {
		keys := cfg.RoutingKeys
		if len(keys) == 0 {
			keys = []string{"#"}
		}
		rmqOpts = append(
			rmqOpts,
			rmq.WithConsumerOptionsExchangeName(cfg.Exchange),
			rmq.WithConsumerOptionsExchangeKind(cmp.Or(cfg.ExchangeKind, "topic")),
			rmq.WithConsumerOptionsExchangeDeclare,
			rmq.WithConsumerOptionsExchangeDurable,
		)
		for _, k := range keys {
			rmqOpts = append(rmqOpts, rmq.WithConsumerOptionsRoutingKey(k))
		}
	}

	rc, err := rmq.NewConsumer(conn.conn, cfg.Queue, rmqOpts...)
	if err != nil {
		return nil, fmt.Errorf("rabbitmq: new consumer: %w", err)
	}
	c := &Consumer{log: log, cfg: cfg, rc: rc, run: consume.Config{
		Log:            log,
		Name:           cfg.Name,
		System:         "rabbitmq",
		Envelope:       broker.CloudEvents{},
		Handler:        h,
		Hold:           maxHold,
		Metrics:        cfg.Metrics,
		TracerProvider: cfg.TracerProvider,
	}}
	for _, opt := range opts {
		opt.applyConsumer(c)
	}
	c.runner = consume.New(c.run)
	return c, nil
}

// Name identifies the consumer in the supervisor and logs.
func (c *Consumer) Name() string { return c.cfg.Name }

// Start consumes until ctx is canceled (or Stop closes the consumer). Run
// blocks with automatic reconnection; a watcher goroutine closes it on cancel.
func (c *Consumer) Start(ctx context.Context) error {
	// The watcher closes the consumer on ctx cancel. It also unblocks when Start
	// returns for any other reason (Run errored / reconnection exhausted), so the
	// goroutine never parks on a context that outlives this Run.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			c.close()
		case <-done:
		}
	}()

	c.log.InfoContext(ctx, "rabbitmq consumer started", "queue", c.cfg.Queue, "consumer", c.cfg.Name)
	err := c.rc.Run(func(d rmq.Delivery) rmq.Action {
		return c.dispatch(ctx, d)
	})
	// Run returns when the consumer is closed; a context-driven shutdown is
	// graceful, not an error.
	if err != nil && ctx.Err() == nil {
		return fmt.Errorf("rabbitmq consumer %q: %w", c.cfg.Name, err)
	}
	return nil
}

// Stop closes the consumer, unblocking Start.
func (c *Consumer) Stop(context.Context) error {
	c.close()
	return nil
}

// close ends the retries first: rc.Close waits for the handlers.
func (c *Consumer) close() {
	c.once.Do(func() {
		c.runner.Stop()
		c.rc.Close()
	})
}

// dispatch takes one delivery through the handler and tells the broker what to
// do with it.
func (c *Consumer) dispatch(ctx context.Context, d rmq.Delivery) rmq.Action {
	return toAction(c.runner.Handle(ctx, consume.Delivery{
		Body:    d.Body,
		Headers: headers(d.Headers, d.ContentType, d.RoutingKey),
		Topic:   d.Exchange,
	}))
}

// toAction maps a verdict onto the go-rabbitmq delivery action.
func toAction(v consume.Verdict) rmq.Action {
	switch v {
	case consume.Return:
		return rmq.NackRequeue
	case consume.Discard:
		return rmq.NackDiscard
	default:
		return rmq.Ack
	}
}

// headers projects the header table, the content_type property and the routing
// key of an AMQP delivery to the headers the envelope reads and
// broker.Message.Headers, dropping non-string values (envelope and trace
// headers are strings), so the consumer span continues the trace the message
// was created in.
func headers(t amqp.Table, contentType, routingKey string) map[string]string {
	if len(t) == 0 && contentType == "" && routingKey == "" {
		return nil
	}
	out := make(map[string]string, len(t)+2)
	for k, v := range t {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	if contentType != "" {
		out[contentTypeHeader] = contentType
	}
	if routingKey != "" {
		out[RoutingKeyHeader] = routingKey
	}
	return out
}
