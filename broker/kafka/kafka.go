package kafka

import (
	"crypto/tls"
	"fmt"
	"time"

	kgo "github.com/segmentio/kafka-go"
)

// dialTimeout bounds a connection of a consumer, the TLS handshake and the
// login included.
const dialTimeout = 10 * time.Second

// Config holds the Kafka connection settings shared by the publisher and
// consumer. Unlike AMQP there is no long-lived shared connection: the writer and
// each reader dial the brokers themselves.
type Config struct {
	// Brokers is the bootstrap broker list, e.g. []string{"localhost:9092"}.
	Brokers []string
	// TLS encrypts the connections to the brokers; nil connects in plain text.
	// An empty tls.Config checks the brokers against the CAs of the system.
	TLS *tls.Config
	// SASL is how the client logs in to the brokers: Plain, SCRAMSHA256 or
	// SCRAMSHA512. The zero value connects without a login.
	SASL SASL
}

// dialer returns how a client of c connects to a broker.
func (c Config) dialer() (*kgo.Dialer, error) {
	d := &kgo.Dialer{Timeout: dialTimeout, TLS: c.TLS.Clone()}
	if c.SASL.mechanism == nil {
		return d, nil
	}
	m, err := c.SASL.mechanism()
	if err != nil {
		return nil, fmt.Errorf("sasl: %w", err)
	}
	d.SASLMechanism = m
	return d, nil
}
