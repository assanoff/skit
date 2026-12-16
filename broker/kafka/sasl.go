package kafka

import (
	"github.com/segmentio/kafka-go/sasl"
	"github.com/segmentio/kafka-go/sasl/plain"
	"github.com/segmentio/kafka-go/sasl/scram"
)

// SASL is how a client logs in to the brokers: Plain, SCRAMSHA256 or
// SCRAMSHA512. The zero value is no login. A printed SASL does not show the
// password.
type SASL struct {
	mechanism func() (sasl.Mechanism, error)
}

// Plain logs in with the mechanism PLAIN. It sends the password as it is, so
// use it with Config.TLS.
func Plain(user, password string) SASL {
	return SASL{mechanism: func() (sasl.Mechanism, error) {
		return plain.Mechanism{Username: user, Password: password}, nil
	}}
}

// SCRAMSHA256 logs in with the mechanism SCRAM-SHA-256, which proves the
// password without sending it.
func SCRAMSHA256(user, password string) SASL {
	return SASL{mechanism: func() (sasl.Mechanism, error) {
		return scram.Mechanism(scram.SHA256, user, password)
	}}
}

// SCRAMSHA512 logs in with the mechanism SCRAM-SHA-512, which proves the
// password without sending it.
func SCRAMSHA512(user, password string) SASL {
	return SASL{mechanism: func() (sasl.Mechanism, error) {
		return scram.Mechanism(scram.SHA512, user, password)
	}}
}
