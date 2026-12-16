package rabbitmq_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/matryer/is"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/broker/rabbitmq"
	"github.com/assanoff/skit/internal/brokertest"
	"github.com/assanoff/skit/retry"
)

// TestPublishConsume sends JSON and binary data through a real RabbitMQ: the
// consumer gets every message it binds with its data, type and topic, and
// records it as a span and in the metrics. The routing key is the type, or
// what WithRoutingKey derives; a message no binding matches is dropped.
// Another envelope works when the publisher and the consumer both take it,
// and a consumer of CloudEvents rejects its messages.
func TestPublishConsume(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	ctx := t.Context()
	_, cfg := brokertest.RabbitMQ(ctx, t)
	conn, err := rabbitmq.Dial(cfg)
	is.NoErr(err)
	t.Cleanup(func() { _ = conn.Close() })

	reg := prometheus.NewRegistry()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	got := make(chan broker.Message, 64)
	cons, err := rabbitmq.NewConsumer(slog.New(slog.DiscardHandler), conn, rabbitmq.ConsumerConfig{
		Queue:          "widgets.test",
		Exchange:       "widgets",
		RoutingKeys:    []string{"ping", "widget.created", "custom"},
		Metrics:        reg,
		TracerProvider: tp,
	}, collect(got))
	is.NoErr(err)
	is.Equal(cons.Name(), "widgets.test") // the queue names the consumer
	done := make(chan error, 1)
	go func() { done <- cons.Start(ctx) }()
	t.Cleanup(func() { <-done })

	pub, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{Source: "test"})
	is.NoErr(err)
	t.Cleanup(func() { _ = pub.Close() })
	waitBound(t, pub, "widgets", got)
	customKey := func(broker.Message) string { return "custom" }
	custom, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{Source: "test"},
		rabbitmq.WithRoutingKey(customKey))
	is.NoErr(err)
	t.Cleanup(func() { _ = custom.Close() })

	created := broker.Message{
		ID: "1", Type: "widget.created", Topic: "widgets",
		ContentType: "application/json", Data: []byte(`{"id":1}`),
	}
	deleted := broker.Message{
		ID: "2", Type: "widget.deleted", Topic: "widgets",
		ContentType: "application/protobuf", Data: []byte{0x08, 0x02, 0xff},
	}
	is.NoErr(pub.Publish(ctx, created))
	is.NoErr(pub.Publish(ctx, deleted)) // no binding for widget.deleted: dropped
	is.NoErr(custom.Publish(ctx, deleted))

	// One queue, one consumer: an unbound message would come before the next.
	for _, want := range []broker.Message{created, deleted} {
		m := receive(t, got)
		is.Equal(m.ID, want.ID)
		is.Equal(m.Type, want.Type)
		is.Equal(m.Source, "test")
		is.Equal(m.ContentType, want.ContentType)
		is.Equal(m.Data, want.Data) // binary data survives as data_base64
		is.Equal(m.Topic, want.Topic)
	}
	// One handler at a time: the first message is done when the second comes.
	is.True(processed(rec, created.ID))
	n, err := testutil.GatherAndCount(reg, "skit_broker_consumed_total")
	is.NoErr(err)
	is.Equal(n, 4) // a series per action of the consumer

	emptyKey := func(broker.Message) string { return "" }
	empty, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{Source: "test"},
		rabbitmq.WithRoutingKey(emptyKey))
	is.NoErr(err)
	t.Cleanup(func() { _ = empty.Close() })
	err = empty.Publish(ctx, created)
	is.True(err != nil)               // no routing key
	is.True(!broker.IsPermanent(err)) // the function is wrong, not the message

	rawGot := make(chan broker.Message, 64)
	rawCons, err := rabbitmq.NewConsumer(slog.New(slog.DiscardHandler), conn, rabbitmq.ConsumerConfig{
		Queue:       "widgets.raw",
		Exchange:    "widgets",
		RoutingKeys: []string{"ping", "widget.raw"},
	}, collect(rawGot), rabbitmq.WithEnvelope(brokertest.Raw{}))
	is.NoErr(err)
	rawDone := make(chan error, 1)
	go func() { rawDone <- rawCons.Start(ctx) }()
	t.Cleanup(func() { <-rawDone })
	rawPub, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{Source: "test"},
		rabbitmq.WithEnvelope(brokertest.Raw{}))
	is.NoErr(err)
	t.Cleanup(func() { _ = rawPub.Close() })
	waitBound(t, rawPub, "widgets", rawGot)

	raw := broker.Message{
		ID: "3", Type: "widget.raw", Topic: "widgets",
		ContentType: "text/plain", Data: []byte("raw"),
	}
	is.NoErr(rawPub.Publish(ctx, raw))
	m := receive(t, rawGot)
	is.Equal(m.ID, raw.ID)
	is.Equal(m.Data, raw.Data)
	is.Equal(m.ContentType, raw.ContentType)
	is.Equal(m.Headers["content-type"], "text/plain") // the content_type property

	// The queue of the CloudEvents consumer binds custom: it gets the raw
	// message first and must reject it, then the CloudEvents one.
	is.NoErr(rawPub.Publish(ctx, broker.Message{ID: "4", Type: "custom", Topic: "widgets"}))
	after := created
	after.ID = "5"
	is.NoErr(pub.Publish(ctx, after))
	is.Equal(receive(t, got).ID, after.ID)
}

// TestDefaultExchange sends a message to the default exchange: it goes to the
// queue its routing key names, which no exchange binds. A direct exchange
// matches the key as is, so a binding with a wildcard takes only that very key.
// A consumer sees the routing key of a delivery under RoutingKeyHeader.
func TestDefaultExchange(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	ctx := t.Context()
	_, cfg := brokertest.RabbitMQ(ctx, t)
	conn, err := rabbitmq.Dial(cfg)
	is.NoErr(err)
	t.Cleanup(func() { _ = conn.Close() })

	queued := make(chan broker.Message, 64)
	start(t, conn, rabbitmq.ConsumerConfig{Queue: "widgets.queued"}, queued)
	direct := make(chan broker.Message, 64)
	start(t, conn, rabbitmq.ConsumerConfig{
		Queue:        "widgets.direct",
		Exchange:     "widgets.direct",
		ExchangeKind: "direct",
		RoutingKeys:  []string{"ping", "widget.*"},
	}, direct)

	toQueue := func(broker.Message) string { return "widgets.queued" }
	queuePub, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{Source: "test"},
		rabbitmq.WithRoutingKey(toQueue))
	is.NoErr(err)
	t.Cleanup(func() { _ = queuePub.Close() })
	waitBound(t, queuePub, rabbitmq.DefaultExchange, queued)
	pub, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{Source: "test"})
	is.NoErr(err)
	t.Cleanup(func() { _ = pub.Close() })
	waitBound(t, pub, "widgets.direct", direct)

	is.NoErr(queuePub.Publish(ctx, broker.Message{ID: "1", Type: "widget.created", Topic: rabbitmq.DefaultExchange}))
	m := receive(t, queued)
	is.Equal(m.ID, "1")
	is.Equal(m.Topic, "") // the default exchange has no name
	is.Equal(m.Headers[rabbitmq.RoutingKeyHeader], "widgets.queued")

	is.NoErr(pub.Publish(ctx, broker.Message{ID: "2", Type: "widget.created", Topic: "widgets.direct"})) // dropped
	is.NoErr(pub.Publish(ctx, broker.Message{ID: "3", Type: "widget.*", Topic: "widgets.direct"}))
	m = receive(t, direct)
	is.Equal(m.ID, "3")
	is.Equal(m.Topic, "widgets.direct")
	is.Equal(m.Headers[rabbitmq.RoutingKeyHeader], "widget.*")
}

// TestRetryAndDeadLetter fails messages through a real RabbitMQ. A message that
// fails for a while is handled in the end. One the handler gives up on goes to
// the dead-letter func with its cause, and without the func to the dead-letter
// exchange of the queue. A consumer that stops in the middle of the retries
// stops at once and requeues the message for the next one.
func TestRetryAndDeadLetter(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	ctx := t.Context()
	c, cfg := brokertest.RabbitMQ(ctx, t)
	conn, err := rabbitmq.Dial(cfg)
	is.NoErr(err)
	t.Cleanup(func() { _ = conn.Close() })
	pub, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{Source: "test"})
	is.NoErr(err)
	t.Cleanup(func() { _ = pub.Close() })

	dead := make(chan broker.Message, 64)
	start(t, conn, rabbitmq.ConsumerConfig{Queue: "orders.dead", Exchange: "orders.dead"}, dead)
	waitBound(t, pub, "orders.dead", dead)
	code, _, err := c.Exec(ctx, []string{
		"rabbitmqctl", "set_policy", "dead", "^orders.plain$", `{"dead-letter-exchange":"orders.dead"}`,
	})
	is.NoErr(err)
	is.Equal(code, 0)

	handled := make(chan broker.Message, 64)
	stuck := make(chan broker.Message, 64)
	flaky := 0
	h := func(_ context.Context, m broker.Message) error {
		switch m.Type {
		case "order.flaky":
			if flaky++; flaky <= 12 {
				return errors.New("db is down")
			}
		case "order.bad":
			return broker.Permanent(errors.New("no such order"))
		case "order.stuck":
			stuck <- m
			return errors.New("db is down")
		}
		handled <- m
		return nil
	}
	// run starts a consumer of its own queue, named like the exchange.
	run := func(name string, h broker.Handler, opts ...rabbitmq.ConsumerOption) (*rabbitmq.Consumer, <-chan error) {
		cons, err := rabbitmq.NewConsumer(slog.New(slog.DiscardHandler), conn,
			rabbitmq.ConsumerConfig{Queue: name, Exchange: name}, h, opts...)
		is.NoErr(err)
		done := make(chan error, 1)
		go func() { done <- cons.Start(ctx) }()
		return cons, done
	}
	send := func(id, typ, topic string) {
		is.NoErr(pub.Publish(ctx, broker.Message{ID: id, Type: typ, Topic: topic, Data: []byte(`{"n":1}`)}))
	}

	cons, done := run("orders", h,
		rabbitmq.WithBackoff(retry.Backoff{Base: time.Millisecond, Max: 20 * time.Millisecond}),
		rabbitmq.WithDeadLetter(broker.DeadLetterTo(pub, "orders.dead")))
	waitBound(t, pub, "orders", handled)
	send("1", "order.flaky", "orders")
	send("2", "order.bad", "orders")
	send("3", "order.paid", "orders")
	is.Equal(receive(t, handled).ID, "1")
	is.Equal(flaky, 13)
	is.Equal(receive(t, handled).ID, "3")
	m := receive(t, dead)
	is.Equal(m.ID, "2")
	is.Equal(string(m.Data), `{"n":1}`)
	is.Equal(m.Headers[broker.DeadLetterTopicHeader], "orders")
	is.Equal(m.Headers[broker.DeadLetterErrorHeader], "no such order")

	send("4", "order.stuck", "orders")
	receive(t, stuck)
	stopped := time.Now()
	is.NoErr(cons.Stop(ctx))
	is.NoErr(<-done)
	is.True(time.Since(stopped) < 5*time.Second) // the retries do not hold Stop
	rescued := make(chan broker.Message, 64)
	start(t, conn, rabbitmq.ConsumerConfig{Queue: "orders"}, rescued)
	is.Equal(receive(t, rescued).ID, "4")

	_, plainDone := run("orders.plain", h)
	t.Cleanup(func() { <-plainDone })
	waitBound(t, pub, "orders.plain", handled)
	send("5", "order.bad", "orders.plain")
	m = receive(t, dead)
	is.Equal(m.ID, "5") // by the policy of the queue
	is.Equal(m.Headers[broker.DeadLetterErrorHeader], "")
}

// start runs a consumer of cfg that sends every message to got until the test
// ends.
func start(t *testing.T, conn *rabbitmq.Conn, cfg rabbitmq.ConsumerConfig, got chan<- broker.Message) {
	t.Helper()
	cons, err := rabbitmq.NewConsumer(slog.New(slog.DiscardHandler), conn, cfg, collect(got))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cons.Start(t.Context()) }()
	t.Cleanup(func() { <-done })
}

// collect returns a handler that sends every message to got.
func collect(got chan<- broker.Message) broker.Handler {
	return func(_ context.Context, m broker.Message) error {
		got <- m
		return nil
	}
}

// waitBound publishes pings to topic until one comes back: the consumer
// declares its queue and binding when it starts, and until then a message is
// unroutable and dropped.
func waitBound(t *testing.T, pub *rabbitmq.Publisher, topic string, got <-chan broker.Message) {
	t.Helper()
	ping := broker.Message{Type: "ping", Topic: topic}
	for range 50 {
		// Before the exchange exists the broker nacks the ping.
		_ = pub.Publish(t.Context(), ping)
		select {
		case <-got:
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	t.Fatal("consumer not bound")
}

// processed reports whether rec holds the RabbitMQ consumer span of the
// message id.
func processed(rec *tracetest.SpanRecorder, id string) bool {
	for _, span := range rec.Ended() {
		attrs := attribute.NewSet(span.Attributes()...)
		system, _ := attrs.Value(semconv.MessagingSystemKey)
		msg, _ := attrs.Value(semconv.MessagingMessageIDKey)
		if span.Name() == "process widgets" && system.AsString() == "rabbitmq" && msg.AsString() == id {
			return true
		}
	}
	return false
}

// receive returns the next message that is not a ping.
func receive(t *testing.T, got <-chan broker.Message) broker.Message {
	t.Helper()
	for {
		select {
		case m := <-got:
			if m.Type != "ping" {
				return m
			}
		case <-time.After(10 * time.Second):
			t.Fatal("message not received")
		}
	}
}
