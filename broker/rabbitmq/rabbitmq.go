package rabbitmq

import (
	"crypto/tls"
	"fmt"
	"net/url"

	rmq "github.com/wagslane/go-rabbitmq"
)

// Config holds the AMQP connection settings.
type Config struct {
	User     string
	Password string
	Host     string
	// Port of the server (default 5672, with TLS 5671).
	Port string
	// VHost is the virtual host to work in (default "/").
	VHost string
	// TLS encrypts the connection; nil connects in plain text. An empty
	// tls.Config checks the server against the CAs of the system.
	TLS *tls.Config
}

func (c Config) amqpURL() string {
	host := c.Host
	if c.Port != "" {
		host += ":" + c.Port
	}
	scheme := "amqp"
	if c.TLS != nil {
		scheme = "amqps"
	}
	u := url.URL{
		Scheme: scheme,
		User:   url.UserPassword(c.User, c.Password),
		Host:   host,
	}
	return u.String()
}

// Conn is a RabbitMQ connection manager. It transparently reconnects, so a
// single Conn is shared by all publishers and consumers in the process.
type Conn struct {
	conn *rmq.Conn
}

// Dial opens a managed connection to RabbitMQ.
func Dial(cfg Config) (*Conn, error) {
	conn, err := rmq.NewConn(cfg.amqpURL(), rmq.WithConnectionOptionsLogging,
		rmq.WithConnectionOptionsConfig(rmq.Config{
			Vhost: cfg.VHost,
			// The client writes the host name into the config it gets.
			TLSClientConfig: cfg.TLS.Clone(),
		}))
	if err != nil {
		return nil, fmt.Errorf("rabbitmq: dial: %w", err)
	}
	return &Conn{conn: conn}, nil
}

// Close closes the underlying connection. Safe to register as a closer cleanup.
func (c *Conn) Close() error {
	if err := c.conn.Close(); err != nil {
		return fmt.Errorf("rabbitmq: close connection: %w", err)
	}
	return nil
}
