#!/usr/bin/env bash
# Heavy modules stay in the packages of skit that need them: a service carries
# a module in its binary and start-up as soon as it imports any package that
# reaches it, used or not. Each rule names a module and the packages allowed to
# reach it ("only"), or the packages that must not ("never"). Examples are left
# out: each shows one module on purpose.
#
# Usage: lint-deps.sh
set -euo pipefail

skit=github.com/assanoff/skit
deps=$(go list -deps -f '{{.ImportPath}}{{range .Deps}} {{.}}{{end}}' ./... | grep "^$skit")
fail=0

# rule fails when a package of skit reaches an import path matching the
# extended regexp $2 and is outside the packages $3 (mode only), or among
# them (mode never).
rule() {
	local bad
	bad=$(awk -v mode="$1" -v re="$2" -v pkgs=" $3 " -v skit="$skit" '
		{ p = substr($1, length(skit) + 2); listed = index(pkgs, " " p " ") > 0 }
		p ~ /^examples\// || listed == (mode == "only") { next }
		{ for (i = 2; i <= NF; i++) if ($i ~ re) { print p " reaches " $i; next } }
	' <<<"$deps")
	if [ -n "$bad" ]; then
		sed 's/^/lint-deps: /' <<<"$bad"
		echo "lint-deps: keep $2 in the packages that need it (scripts/lint-deps.sh)"
		fail=1
	fi
}

rule only 'github.com/redis/go-redis' 'dedup lock/lockredis provider/redis'
rule only 'protovalidate|cel-go|^cel[.]dev/|antlr' 'grpcserver/grpcvalidate'
rule only 'segmentio/kafka-go' 'broker/kafka'
rule only 'amqp091-go|wagslane/go-rabbitmq' 'broker/rabbitmq internal/brokertest'
rule only 'ClickHouse/clickhouse-go' 'chx'
rule only 'getsentry/sentry-go' 'provider/sentry'
rule only 'jackc/pgx' 'dbtest dbx/pg provider/postgres'
rule only 'testcontainers' 'dbtest internal/brokertest'
rule never 'jmoiron/sqlx|/skit/dbx$' 'lock lock/lockredis'

exit $fail
