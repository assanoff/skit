#!/usr/bin/env bash
# Generator check: scaffold a full service with every `skit add` module and
# their variants against this checkout, and the same service on Kafka with a
# consumer, then run the `make check` of each (lint, project rules,
# govulncheck, tests). Needs buf and network access. The services are removed
# on success and kept for inspection on failure.
#
# Usage: gen-check.sh
set -euo pipefail

sdk=$(pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/skit-gen-check.XXXXXX")
svc="$tmp/sample"
skit="$tmp/skit"

go build -o "$skit" ./cmd/skit
"$skit" new github.com/acme/sample --dir "$svc" --full --replace "$sdk" > /dev/null
cd "$svc"

add() {
	echo ">> skit add $*"
	"$skit" add "$@" > /dev/null
}
# wire compiles, in a test file of the service, the line `skit add consumer`
# prints to wire the consumer $1: the BrokerConn of the service fits its
# Runnable.
wire() {
	cat > "internal/app/server/wire_$1_test.go" <<GO
package server

import (
	"context"

	"github.com/acme/sample/internal/app/config"
	"github.com/acme/sample/internal/app/consumers/$1"
)

var _ = func(ctx context.Context, a *App) {
	_, _ = $1.New(a.d.Logger).Runnable(a.d.BrokerConn(ctx), config.ConsumerOpts{}, a.d.Metrics, a.d.TracerProvider)
}
GO
}
# Entity names double as collision checks: note once clashed with template
# locals, page with the skit/page import, order with the order.go helper file,
# item with the handler variables.
add rest widget
add rest note --no-tests
add rest-test note
add rest page
add rest order
add grpc item
add grpc-test item
add consumer order
wire order
add consumer payment --broker kafka
add worker cleanup
add worker mailer --claim
add cron report
add cron digest --lock postgres --schedule "0 3 * * *"
add cron sync --lock redis --schedule @hourly
add event widget-created --core widget
add event order-placed --core order
add http-client billing
add http-client identity --oauth
add migration add-index

make proto > /dev/null
go mod tidy
go generate ./...
make check

# The same service on Kafka: only its broker files differ, and a consumer added
# without --broker takes Kafka and wires on the BrokerConn of the service.
svc="$tmp/sample-kafka"
"$skit" new github.com/acme/sample --dir "$svc" --full --broker kafka --replace "$sdk" > /dev/null
cd "$svc"
add consumer payment
wire payment
go mod tidy
make check

cd "$sdk"
rm -rf "$tmp"
echo "gen-check: OK"
