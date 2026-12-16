package rabbitmq_test

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"testing"

	"github.com/matryer/is"

	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/broker/rabbitmq"
	"github.com/assanoff/skit/internal/brokertest"
)

// TestSecureConnection goes through a real RabbitMQ that takes only TLS
// connections, in a virtual host of its own, whose name needs escaping in an
// AMQP URL. A server of an unknown CA, a connection in plain text and a virtual
// host that does not exist fail the dial.
func TestSecureConnection(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	cfg := brokertest.RabbitMQTLS(t.Context(), t, "/shop/50% orders")
	conn, err := rabbitmq.Dial(cfg)
	is.NoErr(err)
	t.Cleanup(func() { _ = conn.Close() })
	is.Equal(cfg.TLS.ServerName, "") // the config of the caller is not written to

	got := make(chan broker.Message, 64)
	start(t, conn, rabbitmq.ConsumerConfig{Queue: "orders.test", Exchange: "orders"}, got)
	pub, err := rabbitmq.NewPublisher(conn, rabbitmq.PublisherConfig{Source: "test"})
	is.NoErr(err)
	t.Cleanup(func() { _ = pub.Close() })
	waitBound(t, pub, "orders", got)
	is.NoErr(pub.Publish(t.Context(), broker.Message{ID: "1", Type: "order.paid", Topic: "orders"}))
	is.Equal(receive(t, got).ID, "1")

	unknownCA := cfg
	unknownCA.TLS = &tls.Config{}
	_, err = rabbitmq.Dial(unknownCA)
	_, unknown := errors.AsType[x509.UnknownAuthorityError](err)
	is.True(unknown) // an empty config checks the server against the system
	plain := cfg
	plain.TLS = nil
	_, err = rabbitmq.Dial(plain)
	is.True(err != nil) // the server takes no plain text
	noVHost := cfg
	noVHost.VHost = "nope"
	_, err = rabbitmq.Dial(noVHost)
	is.True(err != nil)
}
