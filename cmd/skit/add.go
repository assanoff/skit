package main

import (
	"bufio"
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// addCommand is the parent group for `skit add <kind>`; the work is done by
// its subcommands (rest, ...).
type addCommand struct{}

// addRestCommand scaffolds a REST CRUD module (core + Postgres store + transport)
// for one entity into the current service, following the skit conventions.
type addRestCommand struct {
	Dir     string `long:"dir" default:"." description:"service root containing go.mod (default: current directory)"`
	Module  string `long:"module" description:"module path (default: read from go.mod)"`
	Plural  string `long:"plural" description:"route/table plural (default: <name>+\"s\")"`
	NoTests bool   `long:"no-tests" description:"skip generating tests (add them later with 'skit add rest-test')"`
	Args    struct {
		Name string `positional-arg-name:"name" description:"entity name, e.g. widget or order-line"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addRestCommand) Execute([]string) error {
	return addREST(os.Stdout, addRESTOpts{
		Dir:     c.Dir,
		Module:  c.Module,
		Plural:  c.Plural,
		Name:    c.Args.Name,
		NoTests: c.NoTests,
	})
}

// addRestTestCommand scaffolds tests for an existing REST module: fast API tests
// over a mocked Store (moq) plus an integration suite (testcontainers) that
// drives the real application handler.
type addRestTestCommand struct {
	Dir    string `long:"dir" default:"." description:"service root containing go.mod (default: current directory)"`
	Module string `long:"module" description:"module path (default: read from go.mod)"`
	Plural string `long:"plural" description:"route/table plural (default: <name>+\"s\")"`
	Args   struct {
		Name string `positional-arg-name:"name" description:"entity name, e.g. widget or order-line"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addRestTestCommand) Execute([]string) error {
	return addRESTTest(os.Stdout, addRESTOpts{
		Dir:    c.Dir,
		Module: c.Module,
		Plural: c.Plural,
		Name:   c.Args.Name,
	})
}

// addMigrationCommand scaffolds the next numbered goose migration into
// internal/migrations. The sequence number is derived by scanning existing
// NNNN_*.sql files, so migrations stay ordered and never collide.
type addMigrationCommand struct {
	Dir  string `long:"dir" default:"." description:"service root containing internal/migrations (default: current directory)"`
	Args struct {
		Name string `positional-arg-name:"name" description:"migration name, e.g. add-photos or create-adverts"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addMigrationCommand) Execute([]string) error {
	return addMigration(os.Stdout, c.Dir, c.Args.Name)
}

// migrationsSubdir is where the full scaffold keeps goose SQL migrations.
const migrationsSubdir = "internal/migrations"

// seqRE matches the leading zero-padded sequence on a migration filename, e.g.
// "0007_add_photos.sql" -> "0007".
var seqRE = regexp.MustCompile(`^(\d+)_`)

// addMigration writes internal/migrations/NNNN_<slug>.sql, where NNNN is one
// past the highest existing sequence (0001 when none exist) and <slug> is name
// in lower_snake_case. The migrations directory is created if absent.
func addMigration(out io.Writer, dir, name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid name %q: must start with a letter and contain only letters, digits, '-' or '_'", name)
	}
	if dir == "" {
		dir = "."
	}

	migDir := filepath.Join(dir, filepath.FromSlash(migrationsSubdir))
	seq, err := nextMigrationSeq(migDir)
	if err != nil {
		return err
	}

	slug := strings.ToLower(strings.Join(splitWords(name), "_"))
	dest := filepath.Join(migDir, fmt.Sprintf("%04d_%s.sql", seq, slug))

	if err := writeIfAbsent(out, dest, "templates/migration/migration.sql.tmpl", struct{ Name string }{Name: slug}); err != nil {
		return err
	}

	fmt.Fprintf(out, `
Scaffolded migration %s. Next:

1. Edit the file — replace the SELECT 1 placeholders with your Up/Down SQL.
2. Apply it with your migrate command (e.g. go run ./cmd/<svc> migrate).
`, dest)
	return nil
}

// nextMigrationSeq returns one past the highest NNNN_ prefix among the .sql
// files in dir, or 1 when dir is absent or holds no numbered migrations.
func nextMigrationSeq(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 1, nil
		}
		return 0, err
	}
	maxSeq := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		m := seqRE.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		if n > maxSeq {
			maxSeq = n
		}
	}
	return maxSeq + 1, nil
}

type addRESTOpts struct {
	Dir     string // service root (holds go.mod)
	Module  string // module path; resolved from go.mod when empty
	Plural  string // override for routes/table; defaults to Pkg+"s"
	Name    string // raw entity name
	NoTests bool   // skip generating tests
	Claim   bool   // worker: --claim (queue-backed) variant instead of periodic tick
	Broker  string // consumer: transport for the generated wiring (rmq|kafka)
	Core    string // event: the domain (core/<core>) the event type lives in
}

// restData is the template payload shared by every generated REST file.
type restData struct {
	Module     string // github.com/you/svc
	Pkg        string // widget      — package name (lower, no separators)
	Type       string // Widget      — exported Go type
	Plural     string // widgets     — route path + table name
	UpperSnake string // ORDER_LINE  — env-namespace fragment (consumer config)
	Core       string // widget      — event: package of the domain event type
}

var nameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// goPackageNames are names Go itself rules out for a generated package, on top
// of the keywords.
var goPackageNames = map[string]string{
	"main": "a main package is a program and cannot be imported",
	"init": "init cannot be a package name",
}

// entityNames are the names the core, REST and gRPC templates already use for
// something else; `skit add rest|rest-test|grpc|grpc-test` rejects them.
var entityNames = map[string]string{
	"store":   "the core already declares a Store interface",
	"core":    "the core already declares a Core type",
	"mocks":   "the core keeps its mocks in core/<name>/mocks",
	"harness": "the REST tests share tests/harness_test.go",
	"uuid":    "go generate (moq) fails on a package named like the uuid import",
}

// checkName validates a name that becomes a Go package: the name pattern, what
// Go rules out for a package, then the command's reserved names (nil if none).
func checkName(name string, reserved map[string]string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid name %q: must start with a letter and contain only letters, digits, '-' or '_'", name)
	}
	pkg := strings.ToLower(strings.Join(splitWords(name), ""))
	if token.IsKeyword(pkg) {
		return fmt.Errorf("invalid name %q: %s is a Go keyword", name, pkg)
	}
	if why, ok := goPackageNames[pkg]; ok {
		return fmt.Errorf("invalid name %q: %s", name, why)
	}
	if why, ok := reserved[pkg]; ok {
		return fmt.Errorf("invalid name %q: %s; pick another name", name, why)
	}
	return nil
}

// addREST generates the core, store and REST transport for one entity.
func addREST(out io.Writer, opts addRESTOpts) error {
	if err := checkName(opts.Name, entityNames); err != nil {
		return err
	}

	dir := opts.Dir
	if dir == "" {
		dir = "."
	}

	module := opts.Module
	if module == "" {
		m, err := moduleFromGoMod(dir)
		if err != nil {
			return err
		}
		module = m
	}

	words := splitWords(opts.Name)
	pkg := strings.ToLower(strings.Join(words, ""))
	plural := opts.Plural
	if plural == "" {
		plural = pkg + "s"
	}
	data := restData{
		Module: module,
		Pkg:    pkg,
		Type:   pascal(words),
		Plural: plural,
	}

	// dest path -> embedded template. Writing is idempotent: existing files are
	// skipped (never overwritten), so re-running fills in only what is missing.
	if err := generateCore(out, dir, pkg, data); err != nil {
		return err
	}
	apiPkgDir := filepath.Join(dir, "api", pkg)
	files := []struct{ dest, tmpl string }{
		{filepath.Join(apiPkgDir, "handler.go"), "templates/rest/api.go.tmpl"},
		{filepath.Join(apiPkgDir, "model.go"), "templates/rest/api_model.go.tmpl"},
		{filepath.Join(apiPkgDir, "order.go"), "templates/rest/api_order.go.tmpl"},
		{filepath.Join(apiPkgDir, "filter.go"), "templates/rest/api_filter.go.tmpl"},
	}

	for _, f := range files {
		if err := writeIfAbsent(out, f.dest, f.tmpl, data); err != nil {
			return err
		}
	}

	// Tests are generated alongside the module (API + integration) unless opted
	// out; --no-tests leaves them for a later `skit add rest-test`.
	if !opts.NoTests {
		if err := generateRESTTests(out, dir, data); err != nil {
			return err
		}
	}

	// Detect the full bootstrap (internal/app/deps present) so the next-step
	// wiring hint matches what the project actually looks like.
	_, err := os.Stat(filepath.Join(dir, "internal", "app", "deps"))
	full := err == nil

	printRESTNextSteps(out, data, full, opts.NoTests)
	return nil
}

// addRESTTest generates tests for an existing REST module: the API test (mocked
// Store) in the entity's api package, an integration suite in tests/, and a
// shared tests/ harness (created once, reused by later suites).
func addRESTTest(out io.Writer, opts addRESTOpts) error {
	if err := checkName(opts.Name, entityNames); err != nil {
		return err
	}

	dir := opts.Dir
	if dir == "" {
		dir = "."
	}

	module := opts.Module
	if module == "" {
		m, err := moduleFromGoMod(dir)
		if err != nil {
			return err
		}
		module = m
	}

	words := splitWords(opts.Name)
	pkg := strings.ToLower(strings.Join(words, ""))
	plural := opts.Plural
	if plural == "" {
		plural = pkg + "s"
	}
	data := restData{
		Module: module,
		Pkg:    pkg,
		Type:   pascal(words),
		Plural: plural,
	}

	// The tests target an existing REST module: the store tests need the core,
	// the API and HTTP suites the api package (absent for a gRPC-only entity).
	// Fail early with a clear pointer instead of generating code that won't build.
	hint := "skit add rest " + opts.Name
	if err := requireDir(dir, filepath.Join("core", pkg), hint); err != nil {
		return err
	}
	if err := requireDir(dir, filepath.Join("api", pkg), hint); err != nil {
		return err
	}

	if err := generateRESTTests(out, dir, data); err != nil {
		return err
	}

	printRESTTestNextSteps(out, data)
	return nil
}

// generateRESTTests writes the test suite for one entity, idempotently (existing
// files are skipped, never overwritten). It is shared by `add rest` (which runs
// it unless --no-tests) and `add rest-test`:
//   - api/<pkg>/handler_test.go — fast API tests over a mocked Store (moq)
//   - tests/<pkg>_store_test.go — store integration tests (testcontainers)
//   - tests/<pkg>_test.go       — HTTP integration suite driving the real handler
//   - tests/harness_test.go     — shared harness, created once and reused
func generateRESTTests(out io.Writer, dir string, data restData) error {
	files := []struct{ dest, tmpl string }{
		{filepath.Join(dir, "api", data.Pkg, "handler_test.go"), "templates/rest-test/api_test.go.tmpl"},
		{filepath.Join(dir, "tests", data.Pkg+"_store_test.go"), "templates/rest-test/store_test.go.tmpl"},
		{filepath.Join(dir, "tests", data.Pkg+"_test.go"), "templates/rest-test/integration_test.go.tmpl"},
		{filepath.Join(dir, "tests", "harness_test.go"), "templates/rest-test/harness_test.go.tmpl"},
	}
	for _, f := range files {
		if err := writeIfAbsent(out, f.dest, f.tmpl, data); err != nil {
			return err
		}
	}
	return nil
}

// generateCore writes one entity's Core + Postgres store, transport-agnostic:
// core/<pkg>, core/<pkg>/<pkg>db and core/<pkg>/mocks. Idempotent (existing
// files are skipped). Shared by `add rest` and `add grpc`; the templates use
// only Module/Pkg/Type/Plural, so either command's data renders them.
func generateCore(out io.Writer, dir, pkg string, data any) error {
	corePkgDir := filepath.Join(dir, "core", pkg)
	dbPkgDir := filepath.Join(corePkgDir, pkg+"db")
	files := []struct{ dest, tmpl string }{
		{filepath.Join(corePkgDir, "core.go"), "templates/rest/core.go.tmpl"},
		{filepath.Join(corePkgDir, "model.go"), "templates/rest/core_model.go.tmpl"},
		{filepath.Join(corePkgDir, "filter.go"), "templates/rest/core_filter.go.tmpl"},
		{filepath.Join(corePkgDir, "order.go"), "templates/rest/core_order.go.tmpl"},
		{filepath.Join(dbPkgDir, pkg+"db.go"), "templates/rest/db.go.tmpl"},
		{filepath.Join(dbPkgDir, "model.go"), "templates/rest/db_model.go.tmpl"},
		{filepath.Join(dbPkgDir, "order.go"), "templates/rest/db_order.go.tmpl"},
		{filepath.Join(dbPkgDir, "filter.go"), "templates/rest/db_filter.go.tmpl"},
		// Declares the mocks package so its import resolves before the first
		// `make generate`; moq writes StoreMock alongside this file.
		{filepath.Join(corePkgDir, "mocks", "doc.go"), "templates/rest/mocks_doc.go.tmpl"},
	}
	for _, f := range files {
		if err := writeIfAbsent(out, f.dest, f.tmpl, data); err != nil {
			return err
		}
	}
	return nil
}

// requireDir is the precondition of a generator that extends an existing module:
// it fails with a pointer to the scaffolding command (cmd) when dir/rel is missing.
func requireDir(dir, rel, cmd string) error {
	_, err := os.Stat(filepath.Join(dir, rel))
	if os.IsNotExist(err) {
		return fmt.Errorf("no %s in %s — run `%s` first", rel, dir, cmd)
	}
	return err
}

// writeIfAbsent renders tmpl to dest unless dest already exists — the idempotent
// write used across `add`: re-running fills in only what is missing and never
// clobbers a file a developer may have edited.
func writeIfAbsent(out io.Writer, dest, tmpl string, data any) error {
	switch _, err := os.Stat(dest); {
	case err == nil:
		fmt.Fprintf(out, "  skipped %s (exists)\n", dest)
		return nil
	case !os.IsNotExist(err):
		return err
	}
	if err := renderFile(dest, tmpl, data); err != nil {
		return err
	}
	fmt.Fprintf(out, "  created %s\n", dest)
	return nil
}

// printRESTTestNextSteps prints the mock-generation, tidy and run steps.
func printRESTTestNextSteps(out io.Writer, d restData) {
	fmt.Fprintf(out, `
Scaffolded tests for %[1]q. Next:

1. Resolve the new test dependencies (matryer/is, gofakeit) and the moq tool:

   go mod tidy

2. Generate the Store mock (moq) the API test needs:

   make generate        # or: go generate ./...

3. Run them:

   go test ./api/%[1]s/...   # API tests: mocked store, no docker
   go test ./tests/...       # integration (store + HTTP): needs docker, skipped under -short
`, d.Pkg, d.Type)
}

// Brokers with an SDK adapter, as named by `new --broker` and `add consumer
// --broker`.
const (
	brokerRMQ   = "rmq"
	brokerKafka = "kafka"
)

// checkBroker refuses a broker without an SDK adapter.
func checkBroker(broker string) error {
	if broker != brokerRMQ && broker != brokerKafka {
		return fmt.Errorf("unknown broker %q: want %s or %s", broker, brokerRMQ, brokerKafka)
	}
	return nil
}

// addConsumerCommand scaffolds a broker-agnostic message consumer: a
// broker.Handler for one event stream plus the shared ConsumerOpts config.
type addConsumerCommand struct {
	Dir     string `long:"dir" default:"." description:"service root containing go.mod (default: current directory)"`
	Module  string `long:"module" description:"module path (default: read from go.mod)"`
	Broker  string `long:"broker" choice:"rmq" choice:"kafka" description:"transport for the generated wiring (default: the broker of the service, else rmq)"`
	NoTests bool   `long:"no-tests" description:"skip generating the handler test"`
	Args    struct {
		Name string `positional-arg-name:"name" description:"consumer name, e.g. order or order-refund"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addConsumerCommand) Execute([]string) error {
	return addConsumer(os.Stdout, addRESTOpts{
		Dir:     c.Dir,
		Module:  c.Module,
		Name:    c.Args.Name,
		NoTests: c.NoTests,
		Broker:  c.Broker,
	})
}

// addConsumer generates a broker-agnostic consumer: a broker.Handler in
// internal/app/consumers/<name> that depends only on skit/broker (so the
// transport is a wiring choice), plus the shared config.ConsumerOpts.
func addConsumer(out io.Writer, opts addRESTOpts) error {
	if err := checkName(opts.Name, nil); err != nil {
		return err
	}

	dir := opts.Dir
	if dir == "" {
		dir = "."
	}

	module := opts.Module
	if module == "" {
		m, err := moduleFromGoMod(dir)
		if err != nil {
			return err
		}
		module = m
	}

	words := splitWords(opts.Name)
	pkg := strings.ToLower(strings.Join(words, ""))
	data := restData{
		Module:     module,
		Pkg:        pkg,
		Type:       pascal(words),
		UpperSnake: strings.ToUpper(strings.Join(words, "_")),
	}

	project := projectBroker(dir)
	transport := cmp.Or(opts.Broker, project, brokerRMQ)

	consumerDir := filepath.Join(dir, "internal", "app", "consumers", pkg)
	files := []struct{ dest, tmpl string }{
		{filepath.Join(consumerDir, pkg+".go"), "templates/consumer/consumer.go.tmpl"},
		// Shared across consumers: generated once, skipped when it already exists.
		{filepath.Join(dir, "internal", "app", "config", "consumer.go"), "templates/consumer/config.go.tmpl"},
	}
	// The handler is broker-agnostic; the transport wiring is a separate file so a
	// broker swap replaces one file.
	if err := checkBroker(transport); err != nil {
		return err
	}
	files = append(files, struct{ dest, tmpl string }{
		filepath.Join(consumerDir, pkg+"_"+transport+".go"), "templates/consumer/" + transport + ".go.tmpl",
	})
	if !opts.NoTests {
		files = append(files, struct{ dest, tmpl string }{
			filepath.Join(consumerDir, pkg+"_test.go"), "templates/consumer/consumer_test.go.tmpl",
		})
	}

	for _, f := range files {
		if err := writeIfAbsent(out, f.dest, f.tmpl, data); err != nil {
			return err
		}
	}

	printConsumerNextSteps(out, data, transport, project)
	return nil
}

// projectBroker returns the broker of a service scaffolded by `skit new --full`:
// the adapter of the BrokerConnection its internal/app/deps/broker.go declares
// (*rabbitmq.Conn or kafka.Config), or, in a service made before that alias,
// the one adapter the file imports. It is "" when there is none or it cannot
// tell.
func projectBroker(dir string) string {
	path := filepath.Join(dir, "internal", "app", "deps", "broker.go")
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return ""
	}
	if b := connectionBroker(f); b != "" {
		return b
	}
	return importedBroker(f)
}

// connectionBroker returns the broker of the package that declares the type of
// BrokerConnection in f, or "".
func connectionBroker(f *ast.File) string {
	broker := ""
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "BrokerConnection" {
			return true
		}
		typ := ts.Type
		if star, ok := typ.(*ast.StarExpr); ok {
			typ = star.X
		}
		if sel, ok := typ.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok {
				broker = adapterBroker(pkg.Name)
			}
		}
		return false
	})
	return broker
}

// importedBroker returns the broker of the one adapter f imports, or "" when
// it imports none or both.
func importedBroker(f *ast.File) string {
	broker, n := "", 0
	for _, imp := range f.Imports {
		for _, b := range []string{brokerRMQ, brokerKafka} {
			if imp.Path.Value == strconv.Quote(adapterPath(b)) {
				broker, n = b, n+1
			}
		}
	}
	if n != 1 {
		return ""
	}
	return broker
}

// adapterBroker returns the broker whose SDK adapter package is named pkg, or
// "".
func adapterBroker(pkg string) string {
	for _, b := range []string{brokerRMQ, brokerKafka} {
		if pkg == adapterPkg(b) {
			return b
		}
	}
	return ""
}

// adapterPath is the import path of the SDK adapter of a broker.
func adapterPath(broker string) string {
	return "github.com/assanoff/skit/broker/" + adapterPkg(broker)
}

// printConsumerNextSteps prints the config group and broker wiring a developer
// adds by hand — app-specific and not safe to generate blindly. The transport
// file (<pkg>_rmq.go or <pkg>_kafka.go) builds the consumer, so the wiring is a
// single Runnable call.
func printConsumerNextSteps(out io.Writer, d restData, transport, project string) {
	fmt.Fprintf(out, `
Scaffolded the %[1]q consumer (%[2]s). The handler (%[1]s.go) is broker-agnostic;
the transport lives in %[1]s_%[3]s.go. Next:

1. go mod tidy   # pulls the test dep (matryer/is)

2. Add a config group to ServerOpts (internal/app/config/opts.go):

   %[4]sConsumer ConsumerOpts `+"`"+`group:"%[1]s-consumer" namespace:"consumer-%[1]s" env-namespace:"CONSUMER_%[5]s"`+"`"+`

%[6]s

4. go test ./internal/app/consumers/%[1]s/...
`, d.Pkg, brokerTitle(transport), transport, d.Type, d.UpperSnake, consumerWiring(d, transport, project))
}

// consumerWiring is the step that wires the consumer into initConsumers: on
// the BrokerConn of the service when the transport is its broker, on a
// connection of its own otherwise.
func consumerWiring(d restData, transport, project string) string {
	if transport == project {
		return fmt.Sprintf(`3. Wire it into initConsumers (internal/app/server/server.go), behind the
   Broker.Enabled() switch (empty broker settings turn it off) — the generated
   Runnable builds the %[1]s consumer from config. The consumer command and
   serve run it (server.WithConsumers):

   if a.d.Opts.Broker.Enabled() {
       cons, err := %[2]s.New(a.d.Logger).Runnable(a.d.BrokerConn(ctx), a.d.Opts.%[3]sConsumer, a.d.Metrics, a.d.TracerProvider)
       if err != nil {
           return err
       }
       a.consumers = append(a.consumers, cons)
   }
   // import: %[2]s "%[4]s/internal/app/consumers/%[2]s"`, brokerTitle(transport), d.Pkg, d.Type, d.Module)
	}
	conn := "rabbitmq.Dial(rabbitmq.Config{...})"
	if transport == brokerKafka {
		conn = "kafka.Config{Brokers: ...}"
	}
	return fmt.Sprintf(`3. Wire it into initConsumers (internal/app/server/server.go). The service
   has no %[1]s connection (its BrokerConn, if any, is of another broker), so
   supply one from your own config/env:

   conn := %[2]s // from your config
   cons, err := %[3]s.New(a.d.Logger).Runnable(conn, a.d.Opts.%[4]sConsumer, a.d.Metrics, a.d.TracerProvider)
   if err != nil {
       return err
   }
   a.consumers = append(a.consumers, cons)
   // imports: %[3]s "%[5]s/internal/app/consumers/%[3]s", "github.com/assanoff/skit/broker/%[6]s"`,
		brokerTitle(transport), conn, d.Pkg, d.Type, d.Module, adapterPkg(transport))
}

// adapterPkg names the SDK package of the adapter of a broker.
func adapterPkg(broker string) string {
	if broker == brokerKafka {
		return "kafka"
	}
	return "rabbitmq"
}

// brokerTitle names a broker in prose.
func brokerTitle(broker string) string {
	if broker == brokerKafka {
		return "Kafka"
	}
	return "RabbitMQ"
}

// addWorkerCommand scaffolds a background worker: a periodic tick loop by
// default, or (with --claim) a queue-backed handler driven by a worker.Processor.
type addWorkerCommand struct {
	Dir     string `long:"dir" default:"." description:"service root containing go.mod (default: current directory)"`
	Module  string `long:"module" description:"module path (default: read from go.mod)"`
	Claim   bool   `long:"claim" description:"queue-backed worker (SDK queue: claim/lease/retry) instead of a periodic tick"`
	NoTests bool   `long:"no-tests" description:"skip generating the worker test"`
	Args    struct {
		Name string `positional-arg-name:"name" description:"worker name, e.g. sweeper or photo-import"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addWorkerCommand) Execute([]string) error {
	return addWorker(os.Stdout, addRESTOpts{
		Dir:     c.Dir,
		Module:  c.Module,
		Name:    c.Args.Name,
		NoTests: c.NoTests,
		Claim:   c.Claim,
	})
}

// addWorker generates a background worker into internal/app/workers/<name>:
// a periodic worker.Loop (Tick) by default, or a queue.JobFunc (Handle) run
// by the workers of a queue when opts.Claim is set.
func addWorker(out io.Writer, opts addRESTOpts) error {
	if err := checkName(opts.Name, nil); err != nil {
		return err
	}

	dir := opts.Dir
	if dir == "" {
		dir = "."
	}

	module := opts.Module
	if module == "" {
		m, err := moduleFromGoMod(dir)
		if err != nil {
			return err
		}
		module = m
	}

	words := splitWords(opts.Name)
	pkg := strings.ToLower(strings.Join(words, ""))
	data := restData{
		Module: module,
		Pkg:    pkg,
		Type:   pascal(words),
	}

	mainTmpl := "templates/worker/tick.go.tmpl"
	testTmpl := "templates/worker/tick_test.go.tmpl"
	if opts.Claim {
		mainTmpl = "templates/worker/claim.go.tmpl"
		testTmpl = "templates/worker/claim_test.go.tmpl"
	}

	workerDir := filepath.Join(dir, "internal", "app", "workers", pkg)
	files := []struct{ dest, tmpl string }{
		{filepath.Join(workerDir, pkg+".go"), mainTmpl},
	}
	if !opts.NoTests {
		files = append(files, struct{ dest, tmpl string }{
			filepath.Join(workerDir, pkg+"_test.go"), testTmpl,
		})
	}

	for _, f := range files {
		if err := writeIfAbsent(out, f.dest, f.tmpl, data); err != nil {
			return err
		}
	}

	printWorkerNextSteps(out, data, opts.Claim)
	return nil
}

// printWorkerNextSteps prints the worker-group wiring a developer adds by hand,
// branching on the worker kind (periodic tick vs queue-backed processor).
func printWorkerNextSteps(out io.Writer, d restData, claim bool) {
	if claim {
		fmt.Fprintf(out, `
Scaffolded the %[1]q queue-backed worker (task kind %[1]s.Kind). Next:

1. go mod tidy   # test dep (matryer/is)

2. The full bootstrap provides the queue table as a.d.Queue(ctx)
   (internal/app/deps/store.go); elsewhere provision it at startup:

   q := queue.NewPG(log, db)
   if err := q.EnsureSchema(ctx); err != nil {
       return err
   }

3. Wire the workers of the queue into initWorkers
   (internal/app/server/server.go), behind the Worker.Disabled kill switch:

   if !a.d.Opts.Worker.Disabled {
       mux := queue.NewMux()
       if err := mux.Register(%[1]s.Kind, %[1]s.New(a.d.Logger).Handle); err != nil {
           return err
       }
       ws, err := queue.Workers(a.d.Logger, a.d.Queue(ctx), queue.Config{Queue: %[1]s.Queue},
           mux.Handle, queue.WithMetrics(a.d.Metrics))
       if err != nil {
           return err
       }
       a.workers = append(a.workers, ws...)
   }
   // imports: %[1]s "%[2]s/internal/app/workers/%[1]s", "github.com/assanoff/skit/queue"

4. Enqueue work:
   a.d.Queue(ctx).Schedule(ctx, queue.Params{Queue: %[1]s.Queue, Kind: %[1]s.Kind, Payload: ...})

5. go test ./internal/app/workers/%[1]s/...
`, d.Pkg, d.Module)
		return
	}

	fmt.Fprintf(out, `
Scaffolded the %[1]q periodic worker. Next:

1. go mod tidy   # test dep (matryer/is)

2. Wire it into initWorkers (internal/app/server/server.go), behind the
   Worker.Disabled kill switch:

   if !a.d.Opts.Worker.Disabled {
       a.workers = append(a.workers, %[1]s.New(a.d.Logger).Loop(a.d.Opts.Worker.Interval, a.d.Metrics))
   }
   // import: %[1]s "%[2]s/internal/app/workers/%[1]s"

3. go test ./internal/app/workers/%[1]s/...
`, d.Pkg, d.Module)
}

// cronData is the template payload for a scheduled job.
type cronData struct {
	Module   string
	Pkg      string
	Type     string
	Schedule string // cron spec, e.g. "@every 1m" or "0 3 * * *"
	Locked   bool   // true when --lock != none: gate each tick on a lock.Locker
	Backend  string // lock backend: "postgres" | "redis" | "" (none)
}

// addCronCommand scaffolds a scheduled job into internal/app/crons/<name>: a
// cron.Scheduler-driven job, optionally gated by a distributed lock so it fires
// on at most one replica per tick.
type addCronCommand struct {
	Dir      string `long:"dir" default:"." description:"service root containing go.mod (default: current directory)"`
	Module   string `long:"module" description:"module path (default: read from go.mod)"`
	Schedule string `long:"schedule" default:"@every 1m" description:"cron spec: 5-field cron (min hour dom month dow) or an @-descriptor (@hourly, @every 1h30m)"`
	Lock     string `long:"lock" choice:"none" choice:"postgres" choice:"redis" default:"none" description:"distributed lock so the job runs on one replica per tick, with a five-field or @hourly-like schedule (not @every): none | postgres (advisory lock) | redis (SET NX)"`
	NoTests  bool   `long:"no-tests" description:"skip generating the cron test"`
	Args     struct {
		Name string `positional-arg-name:"name" description:"cron name, e.g. cleanup or daily-report"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addCronCommand) Execute([]string) error {
	return addCron(os.Stdout, c.Dir, c.Module, c.Args.Name, c.Schedule, c.Lock, c.NoTests)
}

// addCron generates a scheduled job into internal/app/crons/<name>. The job runs
// on schedule via a cron.Scheduler; with lockBackend != "none" each tick is
// gated on a lock.Locker so the job fires on one replica per tick. The lock
// needs a schedule that ticks on every replica at once, so @every is refused.
func addCron(out io.Writer, dir, module, name, schedule, lockBackend string, noTests bool) error {
	if err := checkName(name, nil); err != nil {
		return err
	}
	if lockBackend != "none" && strings.HasPrefix(schedule, "@every") {
		return fmt.Errorf("--lock needs a schedule that ticks on every replica at once, "+
			"five fields (\"* * * * *\") or a descriptor such as @hourly: %q counts from "+
			"the start of each replica", schedule)
	}
	if dir == "" {
		dir = "."
	}
	if module == "" {
		m, err := moduleFromGoMod(dir)
		if err != nil {
			return err
		}
		module = m
	}

	words := splitWords(name)
	pkg := strings.ToLower(strings.Join(words, ""))
	data := cronData{
		Module:   module,
		Pkg:      pkg,
		Type:     pascal(words),
		Schedule: schedule,
		Locked:   lockBackend != "none",
		Backend:  lockBackend,
	}
	if !data.Locked {
		data.Backend = ""
	}

	cronDir := filepath.Join(dir, "internal", "app", "crons", pkg)
	files := []struct{ dest, tmpl string }{
		{filepath.Join(cronDir, pkg+".go"), "templates/cron/cron.go.tmpl"},
	}
	if !noTests {
		files = append(files, struct{ dest, tmpl string }{
			filepath.Join(cronDir, pkg+"_test.go"), "templates/cron/cron_test.go.tmpl",
		})
	}

	for _, f := range files {
		if err := writeIfAbsent(out, f.dest, f.tmpl, data); err != nil {
			return err
		}
	}

	printCronNextSteps(out, data)
	return nil
}

// printCronNextSteps prints the worker-group wiring, branching on the lock
// backend (none / postgres / redis) since each builds its Locker differently.
func printCronNextSteps(out io.Writer, d cronData) {
	fmt.Fprintf(out, `
Scaffolded the %[1]q cron (schedule %[2]q). Next:

1. go mod tidy   # deps: robfig/cron, matryer/is
`, d.Pkg, d.Schedule)

	switch d.Backend {
	case "postgres":
		fmt.Fprintf(out, `
2. Wire it into initWorkers (internal/app/server/server.go), building a
   Postgres advisory-lock Locker:

   locker := lockpg.New(a.d.DB(ctx), a.d.Logger)
   sched, err := %[1]s.New(a.d.Logger, locker).Scheduler(a.d.Metrics, a.d.TracerProvider)
   if err != nil { return err }
   a.workers = append(a.workers, sched)
   // imports: %[1]s "%[2]s/internal/app/crons/%[1]s", "github.com/assanoff/skit/lock/lockpg"

3. go test ./internal/app/crons/%[1]s/...
`, d.Pkg, d.Module)
	case "redis":
		fmt.Fprintf(out, `
2. Add Redis to deps — the options, the Deps field and the initializer to
   copy are in the package doc: go doc github.com/assanoff/skit/provider/redis.
   Then wire the job into initWorkers (internal/app/server/server.go),
   building a Redis Locker:

   locker := lockredis.New(a.d.Redis(ctx), a.d.Logger)
   sched, err := %[1]s.New(a.d.Logger, locker).Scheduler(a.d.Metrics, a.d.TracerProvider)
   if err != nil { return err }
   a.workers = append(a.workers, sched)
   // imports: %[1]s "%[2]s/internal/app/crons/%[1]s", "github.com/assanoff/skit/lock/lockredis"

3. go test ./internal/app/crons/%[1]s/...
`, d.Pkg, d.Module)
	default:
		fmt.Fprintf(out, `
2. Wire it into initWorkers (internal/app/server/server.go):

   sched, err := %[1]s.New(a.d.Logger).Scheduler(a.d.Metrics, a.d.TracerProvider)
   if err != nil { return err }
   a.workers = append(a.workers, sched)
   // import: %[1]s "%[2]s/internal/app/crons/%[1]s"

   Note: without a lock this fires on EVERY replica. Use --lock postgres|redis
   with a five-field or @hourly-like schedule to run it on one replica per
   tick.

3. go test ./internal/app/crons/%[1]s/...
`, d.Pkg, d.Module)
	}
}

// addEventCommand scaffolds a domain event: a typed payload plus its route
// into the queue of events and its publishing handler — the producing side
// that complements `add consumer`.
type addEventCommand struct {
	Dir     string `long:"dir" default:"." description:"service root containing go.mod (default: current directory)"`
	Module  string `long:"module" description:"module path (default: read from go.mod)"`
	Plural  string `long:"plural" description:"event/topic plural (default: <core>+\"s\")"`
	Core    string `long:"core" required:"yes" description:"domain the event type lives in (core/<core>), e.g. widget"`
	NoTests bool   `long:"no-tests" description:"skip generating the event test"`
	Args    struct {
		Name string `positional-arg-name:"name" description:"event name, e.g. advert-created or order-paid"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addEventCommand) Execute([]string) error {
	return addEvent(os.Stdout, addRESTOpts{
		Dir:     c.Dir,
		Module:  c.Module,
		Plural:  c.Plural,
		Name:    c.Args.Name,
		NoTests: c.NoTests,
		Core:    c.Core,
	})
}

// addEvent generates a domain event: its typed payload in the domain
// (core/<core>/<name>.go, no queue import) and, in internal/app/events/<name>,
// Route, its route into the queue of events, and Handle, its publishing
// handler.
func addEvent(out io.Writer, opts addRESTOpts) error {
	if err := checkName(opts.Name, nil); err != nil {
		return err
	}
	if err := checkName(opts.Core, entityNames); err != nil {
		return fmt.Errorf("--core: %w", err)
	}

	dir := opts.Dir
	if dir == "" {
		dir = "."
	}

	module := opts.Module
	if module == "" {
		m, err := moduleFromGoMod(dir)
		if err != nil {
			return err
		}
		module = m
	}

	words := splitWords(opts.Name)
	coreWords := splitWords(opts.Core)
	typ, nameErr := eventTypeName(words, coreWords)
	if nameErr != nil {
		return nameErr
	}
	pkg := strings.ToLower(strings.Join(words, ""))
	core := strings.ToLower(strings.Join(coreWords, ""))
	data := restData{
		Module: module,
		Pkg:    pkg,
		Type:   typ,
		Plural: cmp.Or(opts.Plural, core+"s"),
		Core:   core,
	}

	eventsDir := filepath.Join(dir, "internal", "app", "events")
	pkgDir := filepath.Join(eventsDir, pkg)
	files := []struct{ dest, tmpl string }{
		{filepath.Join(dir, "core", core, pkg+".go"), "templates/event/core_event.go.tmpl"},
		{filepath.Join(pkgDir, pkg+".go"), "templates/event/event.go.tmpl"},
	}
	if !opts.NoTests {
		files = append(files, struct{ dest, tmpl string }{
			filepath.Join(pkgDir, pkg+"_test.go"), "templates/event/event_test.go.tmpl",
		})
	}
	for _, f := range files {
		if err := writeIfAbsent(out, f.dest, f.tmpl, data); err != nil {
			return err
		}
	}

	// The full bootstrap (internal/app/deps present) already builds the queue,
	// its registry, the Mux of the events and their workers; the hints point
	// there.
	_, err := os.Stat(filepath.Join(dir, "internal", "app", "deps"))
	printEventNextSteps(out, data, err == nil)
	return nil
}

// eventTypeName names the event type in its domain package: the event name
// without the domain prefix, so widget-created in core/widget is
// widget.Created, not the stuttering widget.WidgetCreated.
func eventTypeName(words, core []string) (string, error) {
	n := len(core)
	if len(words) < n || !strings.EqualFold(strings.Join(words[:n], ""), strings.Join(core, "")) {
		return pascal(words), nil
	}
	if len(words) == n {
		name := strings.Join(words, "-")
		return "", fmt.Errorf("event name %q names the domain, not the event (e.g. %s-created)", name, name)
	}
	return pascal(words[n:]), nil
}

// printEventNextSteps prints the event wiring a developer adds by hand: route
// the event, publish it, run the workers of the queue of events, and schedule
// it from the domain through its store.
func printEventNextSteps(out io.Writer, d restData, full bool) {
	// [1]=Pkg [2]=Module [3]=Type [4]=Core
	fmt.Fprintf(out, `
Scaffolded the %[1]q event: %[4]s.%[3]s (core/%[4]s), its route and handler
%[1]s.Route and %[1]s.Handle, type %[1]s.EventType, topic %[1]s.Topic
(internal/app/events/%[1]s). Next:

1. go mod tidy   # test dep (matryer/is)
`, d.Pkg, d.Module, d.Type, d.Core)

	if full {
		fmt.Fprintf(out, `
2. Route the event in the Registry provider (internal/app/deps/store.go) and
   publish it in the Events provider (internal/app/deps/broker.go); the workers
   of the queue of events run when the broker is on (addEventWorkers):

   if err := %[1]s.Route(reg, EventsQueue, c.EventRoute()); err != nil { return nil, err }
   if err := %[1]s.Handle(mux, pub); err != nil { return nil, err }
   // import: "%[2]s/internal/app/events/%[1]s"

3. Build the %[4]s store with tasks (internal/app/deps/%[4]s.go) — c.Tasks
   binds them to the transaction:

   %[4]sdb.NewStore(c.Logger, c.DB(ctx), %[4]sdb.WithTasks(c.Tasks(ctx)))
`, d.Pkg, d.Module, d.Type, d.Core)
	}
	if !full {
		fmt.Fprintf(out, `
2. Route and publish the event at startup, run the workers of the queue of
   events and build the %[4]s store with tasks (pub = rabbitmq/kafka NewPublisher):

   q := queue.NewPG(log, db); _ = q.EnsureSchema(ctx)
   reg, mux := queue.NewRegistry(), queue.NewMux()
   _ = %[1]s.Route(reg, "events", queue.WithEncoder(outbox.JSON)) // queue.Drop() with no broker
   _ = %[1]s.Handle(mux, pub)
   _ = reg.Check("events", mux)
   events, _ := queue.Workers(log, q, outbox.Config("events"), mux.Handle, queue.WithMetrics(metrics))
   workers = append(workers, events...)
   store := %[4]sdb.NewStore(log, db, %[4]sdb.WithTasks(func(tx *dbx.Tx) *queue.Scheduler {
       return queue.Bind(tx, q, reg)
   }))
`, d.Pkg, d.Module, d.Type, d.Core)
	}

	fmt.Fprintf(out, `
4. Schedule from the %[4]s core through its store, atomic with the domain write:

   err := c.store.WithinTranTasks(ctx, func(r Repo, s Scheduler) error {
       // ... domain writes through r ...
       return s.Schedule(ctx, %[3]s{ID: id})
   })
   // Kafka keeps the events of one aggregate in order with kafka.WithPartitionKey
   // on the publisher; RabbitMQ routes by the event type.

5. go test ./internal/app/events/%[1]s/...
`, d.Pkg, d.Module, d.Type, d.Core)
}

// addGRPCCommand scaffolds a gRPC module for one entity: a .proto contract plus
// a thin handler that adapts the generated service to the entity's Core. It
// generates core/<name> + store when missing.
type addGRPCCommand struct {
	Dir    string `long:"dir" default:"." description:"service root containing go.mod (default: current directory)"`
	Module string `long:"module" description:"module path (default: read from go.mod)"`
	Plural string `long:"plural" description:"List RPC / list-field plural, also the table name when the core is generated (default: <name>+\"s\")"`
	Args   struct {
		Name string `positional-arg-name:"name" description:"entity name, e.g. widget or order-line"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addGRPCCommand) Execute([]string) error {
	return addGRPC(os.Stdout, addRESTOpts{
		Dir:    c.Dir,
		Module: c.Module,
		Plural: c.Plural,
		Name:   c.Args.Name,
	})
}

// grpcData is the template payload for the generated proto + handler.
type grpcData struct {
	Module     string // github.com/you/svc
	Pkg        string // widget    — package name + proto package (lower, no separators)
	Type       string // Widget    — exported Go type / message name
	Snake      string // widget / order_line — proto singular field (pascalizes back to Type)
	Plural     string // widgets   — proto list field
	PluralType string // Widgets   — List RPC / list builder field (pascal of Plural)
}

// addGRPC generates a .proto contract and a gRPC handler adapting it to the Core;
// it generates core/<name> + store when missing.
func addGRPC(out io.Writer, opts addRESTOpts) error {
	if err := checkName(opts.Name, entityNames); err != nil {
		return err
	}

	dir := opts.Dir
	if dir == "" {
		dir = "."
	}

	module := opts.Module
	if module == "" {
		m, err := moduleFromGoMod(dir)
		if err != nil {
			return err
		}
		module = m
	}

	words := splitWords(opts.Name)
	pkg := strings.ToLower(strings.Join(words, ""))
	plural := opts.Plural
	if plural == "" {
		plural = pkg + "s"
	}
	data := grpcData{
		Module:     module,
		Pkg:        pkg,
		Type:       pascal(words),
		Snake:      strings.ToLower(strings.Join(words, "_")),
		Plural:     plural,
		PluralType: pascal(splitWords(plural)),
	}

	protoFile := filepath.Join(dir, "proto", pkg, "v1", pkg+".proto")
	handlerFile := filepath.Join(dir, "internal", "app", "handlers", pkg+"grpc", pkg+"grpc.go")
	files := []struct{ dest, tmpl string }{
		{protoFile, "templates/grpc/proto.tmpl"},
		{handlerFile, "templates/grpc/handler.go.tmpl"},
	}
	for _, f := range files {
		if err := ensureAbsent(f.dest); err != nil {
			return err
		}
	}

	// The handler adapts the entity's Core. Generate Core + store only when the
	// entity has none: an existing core (from `add rest`, or hand-written) is
	// adapted as is, never mixed with generated files.
	_, err := os.Stat(filepath.Join(dir, "core", pkg))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	fresh := os.IsNotExist(err)
	if fresh {
		if err := generateCore(out, dir, pkg, data); err != nil {
			return err
		}
	}

	for _, f := range files {
		if err := renderFile(f.dest, f.tmpl, data); err != nil {
			return err
		}
		fmt.Fprintf(out, "  created %s\n", f.dest)
	}

	// Entity-agnostic bootstrap: the gRPC server + gateway wiring and the docs
	// package. Generated once (idempotent) — the first `add grpc` creates them,
	// later entities reuse them and only wire their service into the seams.
	bootstrap := []struct{ dest, tmpl string }{
		{filepath.Join(dir, "internal", "app", "server", "grpc.go"), "templates/grpc/grpc_bootstrap.go.tmpl"},
		{filepath.Join(dir, "internal", "app", "docs", "docs.go"), "templates/grpc/docs.go.tmpl"},
	}
	for _, f := range bootstrap {
		if err := writeIfAbsent(out, f.dest, f.tmpl, data); err != nil {
			return err
		}
	}

	printGRPCNextSteps(out, data, fresh)
	return nil
}

// printGRPCNextSteps prints the codegen and wiring a developer must run by hand:
// the generated gen/ code and the server registration are app-specific.
func printGRPCNextSteps(out io.Writer, d grpcData, fresh bool) {
	fmt.Fprintf(out, `
Scaffolded the %[1]q gRPC stack (service + gateway + swagger + protovalidate). The handler adapts %[1]s.Core (the d.%[2]sCore provider in deps). Also generated once (idempotent): internal/app/server/grpc.go and internal/app/docs/docs.go. Next:
`, d.Pkg, d.Type)
	if fresh {
		fmt.Fprintf(out, grpcCoreSteps, d.Pkg, d.Type, d.Module, d.Plural, tableDDL(d.Plural))
	}
	fmt.Fprintf(out, `
1. Generate proto -> gRPC + gateway + swagger (needs buf). Run this BEFORE "go mod tidy" — the handler and docs package import the generated code:

   make proto      # buf dep update && buf lint proto && buf generate proto

2. Wire the %[1]s service into the two seams in internal/app/server/grpc.go:
   - installGRPC:      gs.Install(%[1]sgrpc.New(d.%[2]sCore(ctx)))
     import %[1]sgrpc "%[3]s/internal/app/handlers/%[1]sgrpc"
   - gatewayRegistrars: %[1]sv1.Register%[2]sServiceHandler,
     import %[1]sv1 "%[3]s/gen/%[1]s/v1"

3. Wire the bootstrap into the app (once) — internal/cmd/serve.go and http.go,
   in the options list: the gRPC server, and the gateway route set next to
   Install on the API server, both on the same address:
       server.WithServer(c.HTTP.Addr, server.Install, server.GRPCGateway(c.GRPC.Addr)),
       server.WithGRPC(c.GRPC.Addr),

4. go mod tidy && go build ./...

5. Enable at runtime (off by default) and try it:
   GRPC_ADDR=:9090 GRPC_GATEWAY=true GRPC_DOCS=true GRPC_REFLECTION=true go run . serve
   curl -s localhost:8080/v1/%[4]s      # REST via the gateway -> gRPC
   open http://localhost:8080/docs       # Swagger UI

Add tests for the gRPC handler with:  skit add grpc-test %[1]s
`, d.Pkg, d.Type, d.Module, d.Plural)
}

// grpcCoreSteps is the extra step `add grpc` prints when it generated the Core +
// store: the migration and the Core provider (the REST wiring minus Handler).
// [1]=Pkg [2]=Type [3]=Module [4]=Plural [5]=tableDDL.
const grpcCoreSteps = `
0. Generated core/%[1]s (Core + %[1]sdb Postgres store, no REST api/; add it any time with "skit add rest %[1]s"). Add by hand:

   a) migration internal/migrations/NNNN_%[4]s.sql:

%[5]s
   b) internal/app/deps/deps.go: add  %[2]sCore dim.Provider[*%[1]s.Core]  and init%[2]s to Initializers;
      new file internal/app/deps/%[1]s.go:

      var init%[2]s = func(c *Deps) (dim.CleanupFunc, error) {
          c.%[2]sCore = dim.Once(func(ctx context.Context) (*%[1]s.Core, error) {
              store := %[1]sdb.NewStore(c.Logger, c.DB(ctx), %[1]sdb.WithTasks(c.Tasks(ctx)))
              return %[1]s.NewCore(c.Logger, store), nil
          })
          return nil, nil
      }
      // imports: "%[3]s/core/%[1]s", "%[3]s/core/%[1]s/%[1]sdb"
`

// addGRPCTestCommand scaffolds tests for an existing gRPC module: fast unit
// tests over a mocked Store plus bufconn integration tests through the real
// client + interceptor chain. Separate from `add grpc` because the tests import
// the generated proto package, which only exists after codegen (make proto).
type addGRPCTestCommand struct {
	Dir    string `long:"dir" default:"." description:"service root containing go.mod (default: current directory)"`
	Module string `long:"module" description:"module path (default: read from go.mod)"`
	Plural string `long:"plural" description:"List RPC / list-field plural (default: <name>+\"s\")"`
	Args   struct {
		Name string `positional-arg-name:"name" description:"entity name, e.g. widget or order-line"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addGRPCTestCommand) Execute([]string) error {
	return addGRPCTest(os.Stdout, addRESTOpts{
		Dir:    c.Dir,
		Module: c.Module,
		Plural: c.Plural,
		Name:   c.Args.Name,
	})
}

// addGRPCTest generates unit + bufconn integration tests for a gRPC module next
// to its handler (internal/app/handlers/<pkg>grpc/<pkg>grpc_test.go). Idempotent:
// an existing test file is skipped.
func addGRPCTest(out io.Writer, opts addRESTOpts) error {
	if err := checkName(opts.Name, entityNames); err != nil {
		return err
	}

	dir := opts.Dir
	if dir == "" {
		dir = "."
	}
	module := opts.Module
	if module == "" {
		m, err := moduleFromGoMod(dir)
		if err != nil {
			return err
		}
		module = m
	}

	words := splitWords(opts.Name)
	pkg := strings.ToLower(strings.Join(words, ""))
	plural := opts.Plural
	if plural == "" {
		plural = pkg + "s"
	}
	data := grpcData{
		Module:     module,
		Pkg:        pkg,
		Type:       pascal(words),
		Snake:      strings.ToLower(strings.Join(words, "_")),
		Plural:     plural,
		PluralType: pascal(splitWords(plural)),
	}

	// The tests sit next to the handler and drive it over its Core; both come
	// from `add grpc`, so fail early instead of generating code that won't build.
	handlerDir := filepath.Join("internal", "app", "handlers", pkg+"grpc")
	if err := requireDir(dir, handlerDir, "skit add grpc "+opts.Name); err != nil {
		return err
	}

	dest := filepath.Join(dir, handlerDir, pkg+"grpc_test.go")
	if err := writeIfAbsent(out, dest, "templates/grpc-test/handler_test.go.tmpl", data); err != nil {
		return err
	}

	fmt.Fprintf(out, `
Scaffolded gRPC tests for %[1]q. Next:

1. Ensure the proto code is generated (the tests import gen/%[1]s/v1):

   make proto

2. Ensure the Store mock exists (the tests use core/%[1]s/mocks):

   make generate

3. go test ./internal/app/handlers/%[1]sgrpc/...
`, data.Pkg)
	return nil
}

// httpClientData is the template payload for a generated upstream HTTP client.
type httpClientData struct {
	Module string
	Pkg    string
	Type   string
	OAuth  bool // --oauth: scaffold the OAuth2 client_credentials transport
}

// addHTTPClientCommand scaffolds a typed client for an upstream HTTP service:
// the transport (retry, optionally OAuth2) plus an example method, into
// internal/clients/<name>. The business methods and the consumer-side interface
// are the developer's to add.
type addHTTPClientCommand struct {
	Dir     string `long:"dir" default:"." description:"service root containing go.mod (default: current directory)"`
	Module  string `long:"module" description:"module path (default: read from go.mod)"`
	OAuth   bool   `long:"oauth" description:"scaffold an OAuth2 client_credentials transport (token URL + client id/secret + scopes)"`
	NoTests bool   `long:"no-tests" description:"skip generating the client test"`
	Args    struct {
		Name string `positional-arg-name:"name" description:"client name, e.g. indrive or payments"`
	} `positional-args:"yes" required:"yes"`
}

func (c *addHTTPClientCommand) Execute([]string) error {
	return addHTTPClient(os.Stdout, c.Dir, c.Module, c.Args.Name, c.OAuth, c.NoTests)
}

// addHTTPClient generates an upstream HTTP client into internal/clients/<name>:
// a Config + New that builds the skit/httpclient transport (retry, optionally
// OAuth2) and an example typed method. Idempotent (existing files skipped).
func addHTTPClient(out io.Writer, dir, module, name string, oauth, noTests bool) error {
	if err := checkName(name, nil); err != nil {
		return err
	}
	if dir == "" {
		dir = "."
	}
	if module == "" {
		m, err := moduleFromGoMod(dir)
		if err != nil {
			return err
		}
		module = m
	}

	words := splitWords(name)
	pkg := strings.ToLower(strings.Join(words, ""))
	data := httpClientData{
		Module: module,
		Pkg:    pkg,
		Type:   pascal(words),
		OAuth:  oauth,
	}

	clientDir := filepath.Join(dir, "internal", "clients", pkg)
	files := []struct{ dest, tmpl string }{
		{filepath.Join(clientDir, pkg+".go"), "templates/http-client/client.go.tmpl"},
	}
	if !noTests {
		files = append(files, struct{ dest, tmpl string }{
			filepath.Join(clientDir, pkg+"_test.go"), "templates/http-client/client_test.go.tmpl",
		})
	}
	for _, f := range files {
		if err := writeIfAbsent(out, f.dest, f.tmpl, data); err != nil {
			return err
		}
	}

	kind := "plain"
	if oauth {
		kind = "OAuth2 client_credentials"
	}
	fmt.Fprintf(out, `
Scaffolded the %[1]q upstream client (%[2]s transport). Next:

1. go mod tidy   # deps: skit/httpclient%[3]s, matryer/is

2. Replace the example Get%[4]s with your real endpoints (typed req/resp,
   httpclient.DoJSON handles 2xx-decode and non-2xx -> *httpclient.StatusError).

3. Depend on it from the consumer side — declare a narrow interface in the core
   that uses it and inject *%[1]s.Client:

   type %[4]sGateway interface { Get%[4]s(ctx context.Context, id string) (%[1]s.Item, error) }
   // build it in deps/wiring: %[1]s.New(%[1]s.Config{BaseURL: ..., Metrics: c.Metrics%[5]s})

4. go test ./internal/clients/%[1]s/...
`, data.Pkg, kind, oauthDep(oauth), data.Type, oauthConfigHint(oauth))
	return nil
}

// oauthDep names the extra dependency line fragment when OAuth2 is scaffolded.
func oauthDep(oauth bool) string {
	if oauth {
		return " (golang.org/x/oauth2)"
	}
	return ""
}

// oauthConfigHint adds the OAuth2 config fields to the wiring hint.
func oauthConfigHint(oauth bool) string {
	if oauth {
		return ", TokenURL: ..., ClientID: ..., ClientSecret: ..."
	}
	return ""
}

// printRESTNextSteps prints the migration and wiring a developer must add by
// hand — they are app-specific (migration numbering, the deps container) and not
// safe to generate blindly. The wiring hint (step 2) adapts to the project shape:
// the full bootstrap wires through internal/app/deps + internal/app/server, the
// minimal starter directly where the router is built.
func printRESTNextSteps(out io.Writer, d restData, full, noTests bool) {
	// Step 1 — migration (same for both project shapes).
	fmt.Fprintf(out, `
Scaffolded the %[1]q module. Next:

1. Add a migration for the table (e.g. internal/migrations/NNNN_%[2]s.sql). The
   composite index backs the keyset (cursor) listing — GET /%[2]s/cursor:

%[3]s`, d.Pkg, d.Plural, tableDDL(d.Plural))

	// Step 2 — wiring, tailored to the project shape.
	printRESTWiring(out, d, full)

	// Step 3 — tidy/build (same for both).
	fmt.Fprintf(out, `
3. go mod tidy && go build ./...
`)

	// Step 4 — the generated tests, or a pointer to add them when skipped.
	printRESTTests(out, d.Pkg, noTests)
}

// printRESTWiring prints step 2: the full bootstrap wires through
// internal/app/deps + internal/app/server, the minimal starter directly where
// the router is built.
func printRESTWiring(out io.Writer, d restData, full bool) {
	if full {
		// [1]=Pkg [2]=Type [3]=Module
		fmt.Fprintf(out, `
2. Wire it into the full bootstrap:

   a) internal/app/deps/deps.go — add providers to Deps and register the initializer:

      %[2]sCore    dim.Provider[*%[1]s.Core]
      %[2]sHandler dim.Provider[*%[1]sapi.Handler]
      // ... add init%[2]s to the Initializers slice

   b) new file internal/app/deps/%[1]s.go:

      var init%[2]s = func(c *Deps) (dim.CleanupFunc, error) {
          c.%[2]sCore = dim.Once(func(ctx context.Context) (*%[1]s.Core, error) {
              store := %[1]sdb.NewStore(c.Logger, c.DB(ctx), %[1]sdb.WithTasks(c.Tasks(ctx)))
              return %[1]s.NewCore(c.Logger, store), nil
          })
          c.%[2]sHandler = dim.Once(func(ctx context.Context) (*%[1]sapi.Handler, error) {
              return %[1]sapi.New(c.%[2]sCore(ctx)), nil
          })
          return nil, nil
      }
      // imports: "%[3]s/core/%[1]s", "%[3]s/core/%[1]s/%[1]sdb", %[1]sapi "%[3]s/api/%[1]s"

   c) internal/app/server (Install) — register the routes on the handle seam:

      a.d.%[2]sHandler(ctx).Routes(handle)
`, d.Pkg, d.Type, d.Module)
		return
	}
	// [1]=Pkg [2]=Module
	fmt.Fprintf(out, `
2. Wire it where you build the router:

   store := %[1]sdb.NewStore(log, db)
   core  := %[1]s.NewCore(log, store)
   %[1]sapi.New(core).Routes(r.HandleApp)   // import alias: %[1]sapi "%[2]s/api/%[1]s"
`, d.Pkg, d.Module)
}

// printRESTTests prints step 4: the generated tests, or how to add them when
// they were skipped.
func printRESTTests(out io.Writer, pkg string, noTests bool) {
	if noTests {
		fmt.Fprintf(out, `
4. Tests were skipped (--no-tests). Add API + integration tests with:

   skit add rest-test %[1]s
`, pkg)
		return
	}
	fmt.Fprintf(out, `
4. Tests were generated: api/%[1]s (mocked store, no docker) and tests/ (store +
   HTTP integration against a real Postgres via testcontainers, skipped under
   -short). After 'go mod tidy' and 'make generate' (for the moq mock):

   go test ./api/%[1]s/...   # no docker
   go test ./tests/...       # needs docker
`, pkg)
}

// tableDDL is the migration for one entity's table, as the generated store
// expects it; the composite index backs the keyset (cursor) listing. Shared by
// the `add rest` and `add grpc` next-steps.
func tableDDL(plural string) string {
	return fmt.Sprintf(`   CREATE TABLE %[1]s (
       id          UUID PRIMARY KEY,
       name        TEXT NOT NULL,
       description TEXT NOT NULL DEFAULT '',
       created_at  TIMESTAMPTZ NOT NULL,
       updated_at  TIMESTAMPTZ NOT NULL
   );
   CREATE INDEX %[1]s_created_at_id_desc_idx ON %[1]s (created_at DESC, id DESC);
`, plural)
}

// moduleFromGoMod reads the module path from dir/go.mod.
func moduleFromGoMod(dir string) (string, error) {
	path := filepath.Join(dir, "go.mod")
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("no go.mod in %s — run this from a service root or pass --module", dir)
		}
		return "", err
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if rest, ok := strings.CutPrefix(line, "module "); ok {
			return strings.TrimSpace(rest), nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("no module declaration found in %s", path)
}

// splitWords splits an identifier into its words on separators (-, _, space, .)
// and camelCase boundaries, so "order-line", "order_line" and "orderLine" all
// yield ["order", "line"].
func splitWords(s string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = nil
		}
	}
	var prev rune
	for i, r := range s {
		switch {
		case r == '-' || r == '_' || r == ' ' || r == '.':
			flush()
		case unicode.IsUpper(r) && i > 0 && (unicode.IsLower(prev) || unicode.IsDigit(prev)):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
		prev = r
	}
	flush()
	return words
}

// pascal joins words into an exported Go identifier (PascalCase).
func pascal(words []string) string {
	var b strings.Builder
	for _, w := range words {
		if w == "" {
			continue
		}
		b.WriteString(strings.ToUpper(w[:1]))
		b.WriteString(strings.ToLower(w[1:]))
	}
	return b.String()
}
