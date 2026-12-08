# Contributing to skit

Thanks for your interest in improving skit. It is a single Go module
(`github.com/assanoff/skit`); the runnable showcase lives in a separate repo,
[`skit-x`](https://github.com/assanoff/skit-x), which imports this SDK.

## Prerequisites

- **Go 1.27+** (see `go.mod`).
- `make tools` installs the dev tools (golangci-lint, gofumpt, gonew, gorelease,
  and the protobuf codegen tools).
- Docker — only for integration tests (which run in the showcase repo).

## Development workflow

```bash
make build   # compile all packages
make vet     # go vet ./...
make test    # unit tests (short, race) with per-package coverage
make lint    # golangci-lint
make fmt     # gofumpt + goimports
```

Run `make build vet test lint` before opening a pull request. CI runs the same
checks on every push to `master` and on pull requests, plus a `gorelease` API
diff (see [RELEASING.md](RELEASING.md)).

## Conventions

- **One `doc.go` per package** — every package carries a package-level doc
  comment (overview + a short usage example). New packages must add one.
- **Exported symbols are documented** — enforced by the linter (`revive`,
  `exported`).
- **Tests use [`matryer/is`](https://github.com/matryer/is)** (not testify).
  Integration tests use the `dbtest` helper / testcontainers.
- **Pass dependencies explicitly** — thread `*dbx.DB`, transactions, loggers,
  and other dependencies as function arguments; never smuggle them through
  `context.Context`.
- **Keep the SDK self-contained** — no references to private or upstream source
  projects in code, comments, or docs.
- Match the surrounding code: naming, functional options, and error handling via
  the `errs` package.

## Functions or interfaces

A function is not a goal. Replace an interface with a function type only when
it makes the design, the tests or the code more idiomatic; otherwise keep the
interface. The question is what the caller hands over: an action (classify an
error, handle a message, decide whether to retry) or an object (a store, a
client, a verifier that holds keys).

**A function type** when any of these holds:

- implementations have no state — empty structs for one method
  (`bufio.SplitFunc`, `slices.SortFunc`);
- it is a configuration hook with a default: the caller changes one behavior
  rather than supplying a dependency (`http.Client.CheckRedirect`,
  `retry.Config.IsTerminal`);
- implementations are written in place — closures, decorators, middleware
  chains; the sign is an `XFunc` adapter appearing next to the interface;
- tests need many different fakes and each one gets its own wrapper type.

**A struct of function fields** when the caller supplies several operations
together and some are optional or have defaults: an optional operation is a
field left nil, not a second interface and a type assertion (`logger.Events`,
`health.NamedChecker`, `retry.Config`, `worker.ProcessorConfig`). If one object
always supplies all the operations, an interface is simpler.

**An interface**, even with one method, when any of these holds:

- the implementation is a dependency with state or a lifecycle (keys, a client,
  a pool, `Close`, `Run`) that the application keeps in `Deps` and passes
  whole: `worker.Runnable`, `broker.Publisher`, `lock.Locker`, `auditlog.Store`,
  `auth.Verifier`;
- the value implements an interface about itself (`http.Handler`, `error`,
  `rest.ResponseEncoder`, `translation.Translatable`);
- optional capabilities are discovered by type assertion (`io.WriterTo`,
  `http.Flusher`);
- there are several methods that belong to one object;
- the consumer declares the interface and someone else's type implements it
  without glue (`auditqueue.Enqueuer`, implemented by `*queue.PG`);
- the set of implementations is closed (`dbx.Querier`).

What a function costs — the reason not to switch without a gain: gopls cannot
find implementations, functions do not compare and print uselessly in logs and
`%T`, the signature freezes while an interface's implementation grows on its
own, and the call site gets longer when the implementation is a method
(`x.Method` instead of `x`).

A one-method interface and an `XFunc` adapter never live side by side: pick
one. A hook's default is a plain package function; export it, so a caller can
extend rather than replace it, only on request.

## Commits & pull requests

- Keep changes focused, and explain the *what* and *why*.
- Add or update tests for any behavior change.
- Keep `go.mod`/`go.sum` tidy (`make tidy`).
- The public API is diffed against the latest tag by `gorelease`. Breaking
  changes are allowed on `v0.x` but should be called out in the PR description.

## Reporting issues

- **Bugs / features:** open a GitHub issue with a minimal reproduction.
- **Security vulnerabilities:** do **not** open a public issue — follow
  [SECURITY.md](SECURITY.md).

## License

By contributing you agree that your contributions are licensed under the
repository's [MIT License](LICENSE).
