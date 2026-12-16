# skit

[![Go Reference](https://pkg.go.dev/badge/github.com/assanoff/skit.svg)](https://pkg.go.dev/github.com/assanoff/skit)

skit (Service KIT) is a set of building blocks for web services and applications
in Go: REST and gRPC servers, Postgres, queues, message brokers, background
workers, authentication and observability. It is not a framework: import the
packages you need and connect them with plain Go code.

**Documentation and examples: [pkg.go.dev/github.com/assanoff/skit](https://pkg.go.dev/github.com/assanoff/skit).**
Every package explains there how it works and has examples.

**LLM-friendly.** An assistant that writes a service from scratch solves the same
problems in a new way every time. With skit it puts the service together from
ready blocks that are tested, documented and behave the same in every service.
A skill that teaches assistants to work with skit is planned.

**OpenTelemetry.** Traces follow the OpenTelemetry conventions: export over OTLP,
configuration by the standard `OTEL_*` variables, W3C trace context through HTTP,
gRPC and message brokers. Logs carry the trace id, metrics are in the Prometheus
format.

## Start

Add skit to your module (Go 1.27 or later):

```bash
go get github.com/assanoff/skit@latest
```

Or generate a new service and run it:

```bash
go install github.com/assanoff/skit/cmd/skit@latest
skit new github.com/you/svc
cd svc && go mod tidy && go run .
```

[quick-start.md](quick-start.md) goes on from here: a REST and a gRPC module for
the service. [skit-x](https://github.com/assanoff/skit-x) is a complete
application built with skit, and [examples](examples) has two smaller ones.

skit is `v0.x`: a minor version may change the API, so read the
[release notes](https://github.com/assanoff/skit/releases) before an update.

## Packages

| Package | What it gives you |
|---|---|
| **HTTP and gRPC** | |
| [`rest`](https://pkg.go.dev/github.com/assanoff/skit/rest) | typed HTTP handlers on `net/http`; the response format can be your own |
| [`rest/router`](https://pkg.go.dev/github.com/assanoff/skit/rest/router) | routes, groups and middleware on `http.ServeMux` |
| [`rest/mid`](https://pkg.go.dev/github.com/assanoff/skit/rest/mid) | middleware for typed handlers: errors, caching, ETag |
| [`middleware`](https://pkg.go.dev/github.com/assanoff/skit/middleware) | `net/http` middleware: panics, traces, timeouts, CORS, compression |
| [`httpserver`](https://pkg.go.dev/github.com/assanoff/skit/httpserver) | HTTP server with graceful shutdown |
| [`grpcserver`](https://pkg.go.dev/github.com/assanoff/skit/grpcserver) | gRPC server with traces, logs, metrics and error mapping |
| [`grpcgateway`](https://pkg.go.dev/github.com/assanoff/skit/grpcgateway) | JSON over HTTP for a gRPC service |
| [`httpclient`](https://pkg.go.dev/github.com/assanoff/skit/httpclient) | HTTP client with retries and OAuth2 |
| [`httpmw`](https://pkg.go.dev/github.com/assanoff/skit/httpmw) | `http.RoundTripper` middleware, retries with `Retry-After` |
| [`auth`](https://pkg.go.dev/github.com/assanoff/skit/auth) | authentication and roles, JWT built in |
| [`errs`](https://pkg.go.dev/github.com/assanoff/skit/errs) | one error type with codes for HTTP and gRPC |
| [`validate`](https://pkg.go.dev/github.com/assanoff/skit/validate) | struct validation by tags |
| [`page`](https://pkg.go.dev/github.com/assanoff/skit/page), [`order`](https://pkg.go.dev/github.com/assanoff/skit/order) | paging and sorting of lists |
| **Data** | |
| [`dbx`](https://pkg.go.dev/github.com/assanoff/skit/dbx) | SQL helpers and transactions on `sqlx`; [`pg`](https://pkg.go.dev/github.com/assanoff/skit/dbx/pg) for Postgres, [`sqlite`](https://pkg.go.dev/github.com/assanoff/skit/dbx/sqlite) for SQLite |
| [`migrate`](https://pkg.go.dev/github.com/assanoff/skit/migrate) | SQL migrations from an embedded file system |
| [`partition`](https://pkg.go.dev/github.com/assanoff/skit/partition) | time partitions of Postgres tables |
| [`settings`](https://pkg.go.dev/github.com/assanoff/skit/settings) | settings an admin changes while the service runs |
| [`auditlog`](https://pkg.go.dev/github.com/assanoff/skit/auditlog) | history of model changes and the diff between versions |
| [`translation`](https://pkg.go.dev/github.com/assanoff/skit/translation) | translations of the content stored in the database |
| [`i18n`](https://pkg.go.dev/github.com/assanoff/skit/i18n) | translations of static texts and error messages |
| [`chx`](https://pkg.go.dev/github.com/assanoff/skit/chx) | ClickHouse client |
| **Messages and background work** | |
| [`queue`](https://pkg.go.dev/github.com/assanoff/skit/queue) | durable task queues on Postgres |
| [`outbox`](https://pkg.go.dev/github.com/assanoff/skit/outbox) | events published only if their transaction commits |
| [`broker`](https://pkg.go.dev/github.com/assanoff/skit/broker) | one publisher and handler API for [`kafka`](https://pkg.go.dev/github.com/assanoff/skit/broker/kafka) and [`rabbitmq`](https://pkg.go.dev/github.com/assanoff/skit/broker/rabbitmq) |
| [`eventbus`](https://pkg.go.dev/github.com/assanoff/skit/eventbus) | synchronous events inside one process |
| [`worker`](https://pkg.go.dev/github.com/assanoff/skit/worker) | supervised workers, loops and pools |
| [`cron`](https://pkg.go.dev/github.com/assanoff/skit/cron) | jobs on a schedule |
| [`poller`](https://pkg.go.dev/github.com/assanoff/skit/poller) | a value refreshed in the background |
| [`lock`](https://pkg.go.dev/github.com/assanoff/skit/lock) | a job on one replica at a time, by Postgres or Redis |
| [`dedup`](https://pkg.go.dev/github.com/assanoff/skit/dedup) | an operation that runs once per key |
| [`retry`](https://pkg.go.dev/github.com/assanoff/skit/retry) | retries with backoff |
| [`safetick`](https://pkg.go.dev/github.com/assanoff/skit/safetick) | panic recovery for background loops |
| **Observability** | |
| [`otel`](https://pkg.go.dev/github.com/assanoff/skit/otel) | OpenTelemetry traces; [`setup`](https://pkg.go.dev/github.com/assanoff/skit/otel/setup) installs the SDK, [`otlp`](https://pkg.go.dev/github.com/assanoff/skit/otel/otlp) exports the spans |
| [`logger`](https://pkg.go.dev/github.com/assanoff/skit/logger) | JSON logs on `slog` with trace ids |
| [`httplog`](https://pkg.go.dev/github.com/assanoff/skit/httplog) | access log |
| [`metrics`](https://pkg.go.dev/github.com/assanoff/skit/metrics) | Prometheus registry and HTTP metrics |
| [`health`](https://pkg.go.dev/github.com/assanoff/skit/health) | liveness and readiness probes |
| [`debugsrv`](https://pkg.go.dev/github.com/assanoff/skit/debugsrv) | pprof, metrics and probes on a separate port |
| [`buildinfo`](https://pkg.go.dev/github.com/assanoff/skit/buildinfo) | version and revision of the running binary |
| **Application** | |
| [`app`](https://pkg.go.dev/github.com/assanoff/skit/app) | start, supervision and shutdown of a service |
| [`dim`](https://pkg.go.dev/github.com/assanoff/skit/dim) | lazy dependencies from plain functions |
| [`closer`](https://pkg.go.dev/github.com/assanoff/skit/closer) | cleanup in reverse order on shutdown |
| [`config`](https://pkg.go.dev/github.com/assanoff/skit/config) | configuration from flags and environment variables |
| `provider/…` | ready dependencies for `dim`: [`postgres`](https://pkg.go.dev/github.com/assanoff/skit/provider/postgres), [`redis`](https://pkg.go.dev/github.com/assanoff/skit/provider/redis), [`sentry`](https://pkg.go.dev/github.com/assanoff/skit/provider/sentry), [`translator`](https://pkg.go.dev/github.com/assanoff/skit/provider/translator) |
| **Tests and tools** | |
| [`apitest`](https://pkg.go.dev/github.com/assanoff/skit/apitest) | end-to-end tests of an HTTP API |
| [`grpctest`](https://pkg.go.dev/github.com/assanoff/skit/grpctest) | gRPC server in memory |
| [`dbtest`](https://pkg.go.dev/github.com/assanoff/skit/dbtest) | Postgres in Docker for a test |
| [`skit`](https://pkg.go.dev/github.com/assanoff/skit/cmd/skit) | CLI that generates a service and its modules |
