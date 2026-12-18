package kafka_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/matryer/is"
	kgo "github.com/segmentio/kafka-go"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/broker/kafka"
	"github.com/assanoff/skit/internal/brokertest"
	"github.com/assanoff/skit/retry"
)

// TestPublishConsume sends records through a real Kafka one by one, as the
// queue of events does, and reads them back with the consumer: each publish
// takes milliseconds, not the second of the default batch timer, binary data
// survives, and a record carries the key of WithPartitionKey. Another envelope
// works when the publisher and the consumer both take it, and a consumer of
// CloudEvents drops its records.
func TestPublishConsume(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	ctx := t.Context()
	cfg := kafka.Config{Brokers: []string{brokertest.Kafka(ctx, t)}}
	byID := func(m broker.Message) (string, error) { return m.ID, nil }
	pub, err := kafka.NewPublisher(cfg, kafka.PublisherConfig{Source: "test"},
		kafka.WithPartitionKey(byID))
	is.NoErr(err)
	t.Cleanup(func() { _ = pub.Close() })

	msg := func(i int) broker.Message {
		return broker.Message{
			ID: strconv.Itoa(i), Type: "widget.created", Topic: "widgets",
			ContentType: "application/json", Data: fmt.Appendf(nil, `{"id":%d}`, i),
		}
	}
	createTopic(t, pub, msg(0))

	const n = 20
	start := time.Now()
	for i := 1; i <= n; i++ {
		is.NoErr(pub.Publish(ctx, msg(i)))
	}
	elapsed := time.Since(start)
	is.True(elapsed < 2*time.Second) // 1s per record with the default timer
	binary := broker.Message{
		ID: "bin", Type: "widget.deleted", Topic: "widgets",
		ContentType: "application/protobuf", Data: []byte{0x08, 0x02, 0xff},
	}
	is.NoErr(pub.Publish(ctx, binary))

	got := make(chan broker.Message, n+2)
	cons, err := kafka.NewConsumer(slog.New(slog.DiscardHandler), cfg, kafka.ConsumerConfig{
		Topic: "widgets", Group: "test",
	}, func(_ context.Context, m broker.Message) error {
		got <- m
		return nil
	})
	is.NoErr(err)
	done := make(chan error, 1)
	go func() { done <- cons.Start(ctx) }()
	t.Cleanup(func() { <-done })

	for range n + 2 {
		select {
		case m := <-got:
			if m.ID != binary.ID {
				continue
			}
			is.Equal(m.Data, binary.Data) // binary data survives as data_base64
			is.Equal(m.ContentType, binary.ContentType)
		case <-time.After(30 * time.Second):
			t.Fatal("records not received")
		}
	}
	is.Equal(keyOf(ctx, t, cfg.Brokers, "widgets", binary.ID), binary.ID)

	rawPub, err := kafka.NewPublisher(cfg, kafka.PublisherConfig{Source: "test"},
		kafka.WithEnvelope(brokertest.Raw{}))
	is.NoErr(err)
	t.Cleanup(func() { _ = rawPub.Close() })
	raw := broker.Message{
		ID: "raw", Type: "widget.raw", Topic: "widgets.raw",
		ContentType: "text/plain", Data: []byte("raw"),
	}
	createTopic(t, rawPub, raw)
	ce := broker.Message{ID: "ce", Type: "widget.created", Topic: "widgets.raw"}
	is.NoErr(pub.Publish(ctx, ce))

	// Each consumer handles the record of its envelope and drops the other.
	rawGot := consume(ctx, t, cfg, "raw", kafka.WithEnvelope(brokertest.Raw{}))
	ceGot := consume(ctx, t, cfg, "ce")
	m := first(t, rawGot)
	is.Equal(m.ID, raw.ID)
	is.Equal(m.Data, raw.Data)
	is.Equal(m.ContentType, raw.ContentType)
	is.Equal(m.Headers["content-type"], "text/plain")
	is.Equal(first(t, ceGot).ID, ce.ID)
}

// TestRetryAndDeadLetter fails messages through a real Kafka. A message that
// fails for a while holds its partition and is handled in the end, whatever the
// number of attempts. One the handler gives up on goes to the dead-letter topic
// with its cause, and one that fails when the consumer stops goes to the next
// consumer of the group.
func TestRetryAndDeadLetter(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	ctx := t.Context()
	cfg := kafka.Config{Brokers: []string{brokertest.Kafka(ctx, t)}}
	pub, err := kafka.NewPublisher(cfg, kafka.PublisherConfig{Source: "test"})
	is.NoErr(err)
	t.Cleanup(func() { _ = pub.Close() })
	msg := func(id, typ string) broker.Message {
		return broker.Message{ID: id, Type: typ, Topic: "orders", Data: []byte(`{"n":1}`)}
	}
	dead := msg("0", "order.paid")
	dead.Topic = "orders.dead"
	createTopic(t, pub, dead)
	createTopic(t, pub, msg("0", "order.paid"))
	for _, m := range []broker.Message{
		msg("1", "order.flaky"), msg("2", "order.bad"), msg("3", "order.paid"), msg("4", "order.stuck"),
	} {
		is.NoErr(pub.Publish(ctx, m))
	}

	handled := make(chan string, 64)
	stuck := make(chan struct{}, 64)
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
			stuck <- struct{}{}
			return errors.New("db is down")
		}
		handled <- m.ID
		return nil
	}
	start := func(h broker.Handler) (*kafka.Consumer, <-chan error) {
		cons, err := kafka.NewConsumer(slog.New(slog.DiscardHandler), cfg,
			kafka.ConsumerConfig{Topic: "orders", Group: "billing"}, h,
			kafka.WithBackoff(retry.Backoff{Base: time.Millisecond, Max: 20 * time.Millisecond}),
			kafka.WithDeadLetter(broker.DeadLetterTo(pub, "orders.dead")))
		is.NoErr(err)
		done := make(chan error, 1)
		go func() { done <- cons.Start(ctx) }()
		return cons, done
	}
	cons, _ := start(h)

	var got []string
	for !slices.Contains(got, "3") {
		if id := next(t, handled); !slices.Contains(got, id) {
			got = append(got, id) // createTopic sends 0 until the topic is there
		}
	}
	is.Equal(got, []string{"0", "1", "3"}) // in order, 2 given up on
	is.Equal(flaky, 13)
	next(t, stuck)
	is.NoErr(cons.Stop(ctx)) // the consumer keeps failing message 4

	rescued := make(chan string, 64)
	_, done := start(func(_ context.Context, m broker.Message) error {
		rescued <- m.ID
		return nil
	})
	t.Cleanup(func() { <-done })
	is.Equal(next(t, rescued), "4") // the first one not handled

	r := kgo.NewReader(kgo.ReaderConfig{Brokers: cfg.Brokers, Topic: "orders.dead"})
	t.Cleanup(func() { _ = r.Close() })
	readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		rec, err := r.ReadMessage(readCtx)
		is.NoErr(err)
		m, err := broker.CloudEvents{}.Unmarshal(rec.Value, nil)
		is.NoErr(err)
		if m.ID == "0" {
			continue
		}
		is.Equal(m.ID, "2")
		is.Equal(string(m.Data), `{"n":1}`)
		headers := make(map[string]string)
		for _, h := range rec.Headers {
			headers[h.Key] = string(h.Value)
		}
		is.Equal(headers[broker.DeadLetterTopicHeader], "orders")
		is.Equal(headers[broker.DeadLetterErrorHeader], "no such order")
		break
	}
}

// next returns the next value of ch.
func next[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatal("nothing received")
	}
	panic("unreachable")
}

// consume starts a consumer of the group on the topic widgets.raw and returns
// the channel of the messages it handles.
func consume(
	ctx context.Context, t *testing.T, cfg kafka.Config, group string,
	opts ...kafka.ConsumerOption,
) <-chan broker.Message {
	t.Helper()
	got := make(chan broker.Message, 8)
	h := func(_ context.Context, m broker.Message) error {
		got <- m
		return nil
	}
	ccfg := kafka.ConsumerConfig{Topic: "widgets.raw", Group: group}
	cons, err := kafka.NewConsumer(slog.New(slog.DiscardHandler), cfg, ccfg, h, opts...)
	if err != nil {
		t.Fatalf("new consumer %s: %v", group, err)
	}
	done := make(chan error, 1)
	go func() { done <- cons.Start(ctx) }()
	t.Cleanup(func() { <-done })
	return got
}

// first returns the first message of got.
func first(t *testing.T, got <-chan broker.Message) broker.Message {
	t.Helper()
	select {
	case m := <-got:
		return m
	case <-time.After(30 * time.Second):
		t.Fatal("record not received")
	}
	return broker.Message{}
}

// keyOf reads topic from the start up to the record of the message id and
// returns the key of the record.
func keyOf(ctx context.Context, t *testing.T, brokers []string, topic, id string) string {
	t.Helper()
	r := kgo.NewReader(kgo.ReaderConfig{Brokers: brokers, Topic: topic})
	defer func() { _ = r.Close() }()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		rec, err := r.ReadMessage(ctx)
		if err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		m, err := broker.CloudEvents{}.Unmarshal(rec.Value, nil)
		if err == nil && m.ID == id {
			return string(rec.Key)
		}
	}
}

// A publisher WithoutTopicCreation keeps failing on a topic that does not
// exist, and the brokers never create it. The first write of a publisher with
// the default fails as well, while the brokers create the topic, so the test
// keeps publishing past that and then lists the topics with a request that
// creates none.
func TestPublishWithoutTopicCreation(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	ctx := t.Context()
	cfg := kafka.Config{Brokers: []string{brokertest.Kafka(ctx, t)}}
	pub, err := kafka.NewPublisher(cfg, kafka.PublisherConfig{Source: "test"},
		kafka.WithoutTopicCreation())
	is.NoErr(err)
	t.Cleanup(func() { _ = pub.Close() })

	m := broker.Message{ID: "1", Type: "widget.created", Topic: "widgets.typo", Data: []byte(`{}`)}
	for range 10 {
		is.True(errors.Is(pub.Publish(ctx, m), kgo.UnknownTopicOrPartition))
		time.Sleep(200 * time.Millisecond)
	}

	// A topic of a publisher with the default, to see the listing works.
	plain, err := kafka.NewPublisher(cfg, kafka.PublisherConfig{Source: "test"})
	is.NoErr(err)
	t.Cleanup(func() { _ = plain.Close() })
	control := m
	control.Topic = "widgets"
	createTopic(t, plain, control)

	conn, err := kgo.DialContext(ctx, "tcp", cfg.Brokers[0])
	is.NoErr(err)
	t.Cleanup(func() { _ = conn.Close() })
	partitions, err := conn.ReadPartitions() // every topic; asks to create none
	is.NoErr(err)
	topics := map[string]bool{}
	for _, p := range partitions {
		topics[p.Topic] = true
	}
	is.True(topics["widgets"])
	is.True(!topics["widgets.typo"])
}

// createTopic publishes m until it goes through: the first write to a new
// topic creates it and fails until the topic exists.
func createTopic(t *testing.T, pub *kafka.Publisher, m broker.Message) {
	t.Helper()
	var err error
	for range 50 {
		if err = pub.Publish(t.Context(), m); err == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("create topic: %v", err)
}
