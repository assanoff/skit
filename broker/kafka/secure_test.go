package kafka_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/matryer/is"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/broker/kafka"
	"github.com/assanoff/skit/internal/brokertest"
)

// TestSecureConnection goes through a real Kafka that takes only TLS
// connections with a login: the publisher and the consumer log in with every
// mechanism. A wrong password, a broker of an unknown CA and a connection in
// plain text fail the publish.
func TestSecureConnection(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	addr, client := brokertest.KafkaSASL(t.Context(), t)
	brokers := []string{addr}
	for name, login := range map[string]func(user, password string) kafka.SASL{
		"plain":        kafka.Plain,
		"scram-sha256": kafka.SCRAMSHA256,
		"scram-sha512": kafka.SCRAMSHA512,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			is := is.New(t)
			cfg := kafka.Config{
				Brokers: brokers,
				TLS:     client,
				SASL:    login(brokertest.User, brokertest.Password),
			}
			pub, err := kafka.NewPublisher(cfg, kafka.PublisherConfig{Source: "test"})
			is.NoErr(err)
			t.Cleanup(func() { _ = pub.Close() })
			topic := "widgets." + name
			createTopic(t, pub, broker.Message{ID: name, Type: "widget.created", Topic: topic})

			got := make(chan broker.Message, 8)
			cons, err := kafka.NewConsumer(slog.New(slog.DiscardHandler), cfg, kafka.ConsumerConfig{
				Topic: topic, Group: name,
			}, func(_ context.Context, m broker.Message) error {
				got <- m
				return nil
			})
			is.NoErr(err)
			done := make(chan error, 1)
			go func() { done <- cons.Start(t.Context()) }()
			t.Cleanup(func() { <-done })
			is.Equal(first(t, got).ID, name)

			cfg.SASL = login(brokertest.User, "wrong")
			err = publishOnce(t, cfg)
			is.True(err != nil)
			is.True(strings.Contains(err.Error(), "SASL Authentication Failed"))
		})
	}

	is := is.New(t)
	login := kafka.Plain(brokertest.User, brokertest.Password)
	err := publishOnce(t, kafka.Config{Brokers: brokers, TLS: &tls.Config{}, SASL: login})
	_, unknown := errors.AsType[x509.UnknownAuthorityError](err)
	is.True(unknown) // an empty config checks the broker against the system
	err = publishOnce(t, kafka.Config{Brokers: brokers, SASL: login})
	is.True(err != nil) // the broker takes no plain text
}

// publishOnce publishes a message with a new publisher of cfg.
func publishOnce(t *testing.T, cfg kafka.Config) error {
	t.Helper()
	pub, err := kafka.NewPublisher(cfg, kafka.PublisherConfig{Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pub.Close() }()
	return pub.Publish(t.Context(), broker.Message{Type: "widget.created", Topic: "widgets"})
}

// A login the mechanism cannot take fails the constructors, not the first
// connection.
func TestSASLError(t *testing.T) {
	is := is.New(t)
	for _, login := range []func(user, password string) kafka.SASL{kafka.SCRAMSHA256, kafka.SCRAMSHA512} {
		cfg := kafka.Config{Brokers: []string{"b"}, SASL: login("skit", "\x00")} // SCRAM allows no NUL
		_, err := kafka.NewPublisher(cfg, kafka.PublisherConfig{Source: "test"})
		is.True(err != nil)
		_, err = kafka.NewConsumer(slog.New(slog.DiscardHandler), cfg,
			kafka.ConsumerConfig{Topic: "t", Group: "g"},
			func(context.Context, broker.Message) error { return nil })
		is.True(err != nil)
	}
}

// A printed config does not show the password.
func TestSASLHidesPassword(t *testing.T) {
	for _, login := range []func(user, password string) kafka.SASL{kafka.Plain, kafka.SCRAMSHA256, kafka.SCRAMSHA512} {
		cfg := kafka.Config{SASL: login("skit", "s3cret")}
		for _, verb := range []string{"%v", "%+v", "%#v"} {
			if out := fmt.Sprintf(verb, cfg); strings.Contains(out, "s3cret") {
				t.Errorf("%s shows the password: %s", verb, out)
			}
		}
	}
}
