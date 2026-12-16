package brokertest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tcrabbitmq "github.com/testcontainers/testcontainers-go/modules/rabbitmq"

	"github.com/assanoff/skit/broker/rabbitmq"
)

// host is where the tests reach a secured broker; its certificate names it.
const host = "localhost"

// User and Password log in to KafkaSASL.
const (
	User     = "skit"
	Password = "skit-secret"
)

// RabbitMQTLS starts RabbitMQ that takes only TLS connections, with one more
// virtual host, and returns the config to dial that host with. The container is
// removed when the test ends.
func RabbitMQTLS(ctx context.Context, tb testing.TB, vhost string) rabbitmq.Config {
	tb.Helper()
	cert, key, client := selfSigned(tb)
	dir := tb.TempDir()
	certFile := writeFile(tb, dir, "cert.pem", cert)
	keyFile := writeFile(tb, dir, "key.pem", key)
	c, err := tcrabbitmq.Run(ctx, rabbitMQImage, tcrabbitmq.WithSSL(tcrabbitmq.SSLSettings{
		CACertFile:       certFile,
		CertFile:         certFile,
		KeyFile:          keyFile,
		VerificationMode: tcrabbitmq.SSLVerificationModeNone,
	}))
	testcontainers.CleanupContainer(tb, c)
	if err != nil {
		tb.Fatalf("brokertest: start rabbitmq: %v", err)
	}
	run(ctx, tb, c, "rabbitmqctl", "add_vhost", vhost)
	run(ctx, tb, c, "rabbitmqctl", "set_permissions", "-p", vhost, c.AdminUsername, ".*", ".*", ".*")
	port, err := c.MappedPort(ctx, tcrabbitmq.DefaultAMQPSPort)
	if err != nil {
		tb.Fatalf("brokertest: rabbitmq port: %v", err)
	}
	return rabbitmq.Config{
		User:     c.AdminUsername,
		Password: c.AdminPassword,
		Host:     host,
		Port:     port.Port(),
		VHost:    vhost,
		TLS:      client,
	}
}

// KafkaSASL starts a single-node Kafka that takes only TLS connections with a
// login, by PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512 of User and Password. It
// returns the bootstrap address and the TLS config of a client. The container
// is removed when the test ends.
func KafkaSASL(ctx context.Context, tb testing.TB) (addr string, client *tls.Config) {
	tb.Helper()
	const (
		keystore = "/tmp/broker.pem"
		listener = "KAFKA_LISTENER_NAME_CLIENT_"
		scram    = "org.apache.kafka.common.security.scram.ScramLoginModule required;"
	)
	cert, key, client := selfSigned(tb)
	c, addr := runKafka(ctx, tb, "SASL_SSL", map[string]string{
		listener + "SSL_KEYSTORE_TYPE":       "PEM",
		listener + "SSL_KEYSTORE_LOCATION":   keystore,
		listener + "SASL_ENABLED_MECHANISMS": "PLAIN,SCRAM-SHA-256,SCRAM-SHA-512",
		listener + "PLAIN_SASL_JAAS_CONFIG": fmt.Sprintf(
			"org.apache.kafka.common.security.plain.PlainLoginModule required user_%s=%q;", User, Password,
		),
		listener + "SCRAM___SHA___256_SASL_JAAS_CONFIG": scram,
		listener + "SCRAM___SHA___512_SASL_JAAS_CONFIG": scram,
	}, testcontainers.WithFiles(testcontainers.ContainerFile{
		Reader:            bytes.NewReader(append(key, cert...)),
		ContainerFilePath: keystore,
		FileMode:          0o644,
	}))
	// Kafka takes one mechanism of a user per request.
	for _, mechanism := range []string{"SCRAM-SHA-256", "SCRAM-SHA-512"} {
		run(ctx, tb, c, "/opt/kafka/bin/kafka-configs.sh", "--bootstrap-server", "localhost:9092",
			"--alter", "--entity-type", "users", "--entity-name", User,
			"--add-config", mechanism+"=[password="+Password+"]")
	}
	return addr, client
}

// run runs a command in c and fails the test when it fails.
func run(ctx context.Context, tb testing.TB, c testcontainers.Container, cmd ...string) {
	tb.Helper()
	code, out, err := c.Exec(ctx, cmd, tcexec.Multiplexed())
	if err != nil {
		tb.Fatalf("brokertest: %s: %v", cmd[0], err)
	}
	if code != 0 {
		text, _ := io.ReadAll(out)
		tb.Fatalf("brokertest: %s: exit code %d: %s", cmd[0], code, text)
	}
}

// selfSigned returns a certificate of localhost with its key, both in PEM, and
// the config of a client that trusts it.
func selfSigned(tb testing.TB) (cert, key []byte, client *tls.Config) {
	tb.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatalf("brokertest: generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: host},
		DNSNames:              []string{host},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		tb.Fatalf("brokertest: create certificate: %v", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		tb.Fatalf("brokertest: marshal key: %v", err)
	}
	cert = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	key = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(cert)
	return cert, key, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
}

// writeFile writes data to a file of dir and returns its path.
func writeFile(tb testing.TB, dir, name string, data []byte) string {
	tb.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		tb.Fatalf("brokertest: write %s: %v", name, err)
	}
	return path
}
