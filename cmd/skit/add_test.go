package main

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/assanoff/skit/page"
)

// writeGoMod drops a minimal go.mod so addREST can resolve the module path.
func writeGoMod(t *testing.T, dir, module string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+module+"\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAddRESTGeneratesParsableModule(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	var out bytes.Buffer
	if err := addREST(&out, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("addREST: %v", err)
	}

	want := []string{
		"core/widget/core.go",
		"core/widget/model.go",
		"core/widget/filter.go",
		"core/widget/order.go",
		"core/widget/widgetdb/widgetdb.go",
		"core/widget/widgetdb/model.go",
		"core/widget/widgetdb/order.go",
		"core/widget/widgetdb/filter.go",
		"api/widget/handler.go",
		"api/widget/model.go",
		"api/widget/order.go",
		"api/widget/filter.go",
		// Tests are generated alongside the module (no --no-tests): the mocked
		// API test lives with the code, the integration suites in tests/.
		"api/widget/handler_test.go",
		"tests/widget_store_test.go",
		"tests/widget_test.go",
		"tests/harness_test.go",
	}
	fset := token.NewFileSet()
	for _, rel := range want {
		path := filepath.Join(dir, rel)
		src := readFile(t, path)
		if _, err := parser.ParseFile(fset, path, src, parser.AllErrors); err != nil {
			t.Errorf("%s does not parse: %v", rel, err)
		}
	}

	// The generated code references the module path read from go.mod.
	api := readFile(t, filepath.Join(dir, "api/widget/handler.go"))
	if !strings.Contains(api, `widgetcore "github.com/me/svc/core/widget"`) {
		t.Errorf("api import does not use the module path:\n%s", api)
	}
	// Routes are pluralized, and the listing set is scaffolded: offset + cursor.
	if !strings.Contains(api, "GET /widgets") {
		t.Errorf("expected pluralized route /widgets:\n%s", api)
	}
	if !strings.Contains(api, "GET /widgets/cursor") {
		t.Errorf("expected scaffolded cursor route /widgets/cursor:\n%s", api)
	}
	// The core splits filter and ordering into their own files (symmetric with
	// the api and db layers); the store builds the keyset query.
	coreFilter := readFile(t, filepath.Join(dir, "core/widget/filter.go"))
	if !strings.Contains(coreFilter, "type QueryFilter struct") || !strings.Contains(coreFilter, "func (f QueryFilter) Validate()") {
		t.Errorf("core filter.go missing QueryFilter/Validate:\n%s", coreFilter)
	}
	coreOrder := readFile(t, filepath.Join(dir, "core/widget/order.go"))
	if !strings.Contains(coreOrder, "DefaultOrder") || !strings.Contains(coreOrder, "OrderByName") {
		t.Errorf("core order.go missing DefaultOrder/OrderByName:\n%s", coreOrder)
	}
	// The api layer owns the ?order_by allowlist (orderByFields) and parses the
	// listing params into a queryParams struct.
	apiOrder := readFile(t, filepath.Join(dir, "api/widget/order.go"))
	if !strings.Contains(apiOrder, "var orderByFields = map[string]string{") {
		t.Errorf("api order.go missing orderByFields allowlist:\n%s", apiOrder)
	}
	apiFilter := readFile(t, filepath.Join(dir, "api/widget/filter.go"))
	for _, want := range []string{"type queryParams struct", "func parseQueryParams(", "func parseFilter("} {
		if !strings.Contains(apiFilter, want) {
			t.Errorf("api filter.go missing %q:\n%s", want, apiFilter)
		}
	}
	db := readFile(t, filepath.Join(dir, "core/widget/widgetdb/widgetdb.go"))
	for _, want := range []string{
		"func (r *repo) QueryByCursor(",
		"func (s *Store) WithinTran(",
		"func (s *Store) WithinTranTasks(",
		"func NewStore(log *slog.Logger, q dbx.Querier, opts ...Option) *Store",
	} {
		if !strings.Contains(db, want) {
			t.Errorf("store missing %q:\n%s", want, db)
		}
	}
	// The store integration test lives in tests/ (not beside the code) and
	// exercises the listing set against a dbtest Postgres container.
	storeTest := readFile(t, filepath.Join(dir, "tests/widget_store_test.go"))
	if !strings.Contains(storeTest, "package tests") {
		t.Errorf("store test should be in package tests:\n%s", storeTest)
	}
	for _, want := range []string{
		"dbtest.NewPostgres",
		"func TestWidgetStoreCursor(",
		"func TestWidgetStoreFilter(",
		"func TestWidgetStoreOrdering(",
	} {
		if !strings.Contains(storeTest, want) {
			t.Errorf("store test missing %q:\n%s", want, storeTest)
		}
	}
}

func TestAddRESTCamelAndKebabNames(t *testing.T) {
	cases := []struct {
		name      string
		wantPkg   string // package decl
		wantType  string // exported type
		wantRoute string // plural route
	}{
		{"order-line", "package orderline", "type OrderLine struct", "GET /orderlines"},
		{"orderLine", "package orderline", "type OrderLine struct", "GET /orderlines"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeGoMod(t, dir, "github.com/me/svc")
			if err := addREST(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: tc.name}); err != nil {
				t.Fatalf("addREST: %v", err)
			}
			model := readFile(t, filepath.Join(dir, "core/orderline/model.go"))
			if !strings.Contains(model, tc.wantPkg) || !strings.Contains(model, tc.wantType) {
				t.Errorf("model.go missing %q/%q:\n%s", tc.wantPkg, tc.wantType, model)
			}
			api := readFile(t, filepath.Join(dir, "api/orderline/handler.go"))
			if !strings.Contains(api, tc.wantRoute) {
				t.Errorf("api missing route %q:\n%s", tc.wantRoute, api)
			}
		})
	}
}

func TestAddRESTPluralOverride(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	if err := addREST(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "category", Plural: "categories"}); err != nil {
		t.Fatalf("addREST: %v", err)
	}
	api := readFile(t, filepath.Join(dir, "api/category/handler.go"))
	if !strings.Contains(api, "GET /categories") {
		t.Errorf("expected overridden plural /categories:\n%s", api)
	}
}

// The REST main files have fixed names, so an entity named like a helper file
// (order.go, filter.go, model.go) gets both files instead of losing one.
func TestAddRESTEntityNamedLikeHelperFile(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	if err := addREST(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "order"}); err != nil {
		t.Fatalf("addREST: %v", err)
	}
	for _, f := range []string{
		"core/order/core.go", "core/order/order.go",
		"api/order/handler.go", "api/order/order.go",
	} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s not generated: %v", f, err)
		}
	}
}

func TestCheckNameRejectsWhatGoRulesOut(t *testing.T) {
	for _, name := range []string{"case", "Type", "main", "init"} {
		if err := checkName(name, nil); err == nil {
			t.Errorf("checkName(%q) accepted a name Go rules out for a package", name)
		}
	}
}

func TestCheckNameRejectsEntityNames(t *testing.T) {
	for _, name := range []string{"store", "Core", "mocks", "harness", "uuid"} {
		if err := checkName(name, entityNames); err == nil {
			t.Errorf("checkName(%q, entityNames) accepted a reserved name", name)
		}
		// Only the entity commands reserve them; a worker may be called store.
		if err := checkName(name, nil); err != nil {
			t.Errorf("checkName(%q, nil): %v", name, err)
		}
	}
}

func TestAddRESTRejectsReservedNameBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	err := addREST(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "store"})
	if err == nil || !strings.Contains(err.Error(), "Store interface") {
		t.Fatalf("addREST(store) error = %v, want the Store interface reason", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "core")); !os.IsNotExist(err) {
		t.Errorf("addREST(store) wrote core/ before rejecting the name (stat err: %v)", err)
	}
}

func TestAddConsumerGeneratesBrokerAgnosticModule(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	var out bytes.Buffer
	if err := addConsumer(&out, addRESTOpts{Dir: dir, Name: "order-refund"}); err != nil {
		t.Fatalf("addConsumer: %v", err)
	}

	want := []string{
		"internal/app/consumers/orderrefund/orderrefund.go",
		"internal/app/consumers/orderrefund/orderrefund_rmq.go", // default --broker rmq
		"internal/app/consumers/orderrefund/orderrefund_test.go",
		"internal/app/config/consumer.go",
	}
	fset := token.NewFileSet()
	for _, rel := range want {
		path := filepath.Join(dir, rel)
		src := readFile(t, path)
		if _, err := parser.ParseFile(fset, path, src, parser.AllErrors); err != nil {
			t.Errorf("%s does not parse: %v", rel, err)
		}
	}

	// The consumer handler is broker-agnostic: it depends on skit/broker and must
	// NOT name a concrete transport (rabbitmq/kafka) — that is a wiring choice.
	handler := readFile(t, filepath.Join(dir, "internal/app/consumers/orderrefund/orderrefund.go"))
	if !strings.Contains(handler, `"github.com/assanoff/skit/broker"`) {
		t.Errorf("consumer should depend on skit/broker:\n%s", handler)
	}
	for _, transport := range []string{"rabbitmq", "kafka", "nats", "amqp"} {
		if strings.Contains(handler, transport) {
			t.Errorf("consumer must be transport-agnostic but mentions %q:\n%s", transport, handler)
		}
	}
	if !strings.Contains(handler, "func (c *Consumer) Handle(ctx context.Context, m broker.Message) error") {
		t.Errorf("consumer missing the broker.Handler method:\n%s", handler)
	}

	// The transport lives in its own file (rmq here) so a broker swap replaces one
	// file; that file is where the concrete adapter is named. It maps the config
	// onto the consumer of the adapter, which runs the loop.
	rmq := readFile(t, filepath.Join(dir, "internal/app/consumers/orderrefund/orderrefund_rmq.go"))
	for _, want := range []string{"rabbitmq.NewConsumer(", "Queue:          opts.Group", "c.Handle)"} {
		if !strings.Contains(rmq, want) {
			t.Errorf("rmq transport file missing %q:\n%s", want, rmq)
		}
	}

	// --broker kafka emits a Kafka transport file (and no rmq one).
	kdir := t.TempDir()
	writeGoMod(t, kdir, "github.com/me/svc")
	if err := addConsumer(&bytes.Buffer{}, addRESTOpts{Dir: kdir, Name: "payment", Broker: "kafka"}); err != nil {
		t.Fatalf("addConsumer kafka: %v", err)
	}
	if _, err := os.Stat(filepath.Join(kdir, "internal/app/consumers/payment/payment_rmq.go")); !os.IsNotExist(err) {
		t.Errorf("kafka consumer must not emit an rmq transport file (stat err = %v)", err)
	}
	kfk := readFile(t, filepath.Join(kdir, "internal/app/consumers/payment/payment_kafka.go"))
	for _, want := range []string{"kafka.NewConsumer(", "Group:          opts.Group", "c.Handle)"} {
		if !strings.Contains(kfk, want) {
			t.Errorf("kafka transport file missing %q:\n%s", want, kfk)
		}
	}

	// A broker without an adapter is refused before anything is written.
	ndir := t.TempDir()
	writeGoMod(t, ndir, "github.com/me/svc")
	if err := addConsumer(&bytes.Buffer{}, addRESTOpts{Dir: ndir, Name: "ship", Broker: "nats"}); err == nil {
		t.Error("addConsumer nats: want an error, there is no adapter")
	}
	if _, err := os.Stat(filepath.Join(ndir, "internal/app/consumers/ship")); !os.IsNotExist(err) {
		t.Errorf("a refused consumer must not be generated (stat err = %v)", err)
	}

	// The shared config type carries neutral field names (no exchange/routing-key).
	cfg := readFile(t, filepath.Join(dir, "internal/app/config/consumer.go"))
	for _, field := range []string{"Topic", "Group", "Filters", "Concurrency"} {
		if !strings.Contains(cfg, field) {
			t.Errorf("ConsumerOpts missing neutral field %q:\n%s", field, cfg)
		}
	}
}

func TestAddWorkerTickVariant(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	if err := addWorker(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "sweeper"}); err != nil {
		t.Fatalf("addWorker: %v", err)
	}

	src := readFile(t, filepath.Join(dir, "internal/app/workers/sweeper/sweeper.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "sweeper.go", src, parser.AllErrors); err != nil {
		t.Errorf("sweeper.go does not parse: %v", err)
	}
	for _, want := range []string{"func (w *Worker) Tick(", "func (w *Worker) Loop(", "worker.NewLoop("} {
		if !strings.Contains(src, want) {
			t.Errorf("tick worker missing %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, "queue.") {
		t.Errorf("tick worker must not depend on queue:\n%s", src)
	}
}

func TestAddWorkerClaimVariant(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	if err := addWorker(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "photo-import", Claim: true}); err != nil {
		t.Fatalf("addWorker --claim: %v", err)
	}

	src := readFile(t, filepath.Join(dir, "internal/app/workers/photoimport/photoimport.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "photoimport.go", src, parser.AllErrors); err != nil {
		t.Errorf("photoimport.go does not parse: %v", err)
	}
	for _, want := range []string{"Queue = ", "Kind = ", "func (w *Worker) Handle(ctx context.Context, t queue.Task) error", "type Task struct"} {
		if !strings.Contains(src, want) {
			t.Errorf("claim worker missing %q:\n%s", want, src)
		}
	}
}

// TestAddRESTIdempotent verifies re-running addREST does not error and does not
// clobber existing files: a second run skips what is present. It also covers the
// --no-tests-then-fill-in flow: the first run without tests, the second run adds
// only the missing test files.
func TestAddRESTIdempotent(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	// First run without tests: production code only.
	if err := addREST(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget", NoTests: true}); err != nil {
		t.Fatalf("first addREST: %v", err)
	}
	storeTest := filepath.Join(dir, "tests/widget_store_test.go")
	if _, err := os.Stat(storeTest); !os.IsNotExist(err) {
		t.Fatalf("expected no test file after --no-tests, stat err = %v", err)
	}

	// Mark a production file so we can prove the re-run does not overwrite it.
	coreFile := filepath.Join(dir, "core/widget/core.go")
	if err := os.WriteFile(coreFile, []byte("// edited by hand\npackage widget\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Second run with tests: must not error, must fill in the missing tests, and
	// must leave the edited production file untouched.
	if err := addREST(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("second addREST: %v", err)
	}
	if _, err := os.Stat(storeTest); err != nil {
		t.Errorf("expected the store test to be created on the second run: %v", err)
	}
	if got := readFile(t, coreFile); !strings.Contains(got, "edited by hand") {
		t.Errorf("re-run overwrote an existing file:\n%s", got)
	}
}

func TestAddMigrationNumbersAndSlugs(t *testing.T) {
	dir := t.TempDir()
	migDir := filepath.Join(dir, "internal/migrations")
	if err := os.MkdirAll(migDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Seed two existing migrations so the next sequence is 0003.
	for _, n := range []string{"0001_init.sql", "0002_adverts.sql"} {
		if err := os.WriteFile(filepath.Join(migDir, n), []byte("SELECT 1;"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := addMigration(&bytes.Buffer{}, dir, "add-photos"); err != nil {
		t.Fatalf("addMigration: %v", err)
	}

	dest := filepath.Join(migDir, "0003_add_photos.sql") // sequence bumped, kebab -> snake
	src := readFile(t, dest)
	for _, want := range []string{"-- +goose Up", "-- +goose Down", "add_photos"} {
		if !strings.Contains(src, want) {
			t.Errorf("migration missing %q:\n%s", want, src)
		}
	}
}

func TestAddMigrationFirstWhenNoDir(t *testing.T) {
	dir := t.TempDir() // no internal/migrations yet
	if err := addMigration(&bytes.Buffer{}, dir, "create-adverts"); err != nil {
		t.Fatalf("addMigration: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "internal/migrations/0001_create_adverts.sql")); err != nil {
		t.Errorf("expected 0001 migration to be created: %v", err)
	}
}

func TestAddMigrationRejectsBadName(t *testing.T) {
	if err := addMigration(&bytes.Buffer{}, t.TempDir(), "1bad"); err == nil {
		t.Fatal("expected rejection of a name starting with a digit")
	}
}

func TestAddEventGeneratesParsableEvent(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	opts := addRESTOpts{Dir: dir, Name: "advert-created", Core: "advert"}
	if err := addEvent(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("addEvent: %v", err)
	}

	// The type lives in the domain and imports neither outbox nor queue.
	typ := readFile(t, filepath.Join(dir, "core/advert/advertcreated.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "advertcreated.go", typ, parser.AllErrors); err != nil {
		t.Errorf("event type does not parse: %v", err)
	}
	if !strings.Contains(typ, "package advert") || !strings.Contains(typ, "type Created struct") {
		t.Errorf("event type not in the domain package:\n%s", typ)
	}
	if strings.Contains(typ, "skit/outbox") || strings.Contains(typ, "skit/queue") {
		t.Errorf("event type imports outbox or queue:\n%s", typ)
	}

	src := readFile(t, filepath.Join(dir, "internal/app/events/advertcreated/advertcreated.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "advertcreated.go", src, parser.AllErrors); err != nil {
		t.Errorf("event route does not parse: %v", err)
	}
	for _, want := range []string{
		"func Route(", "func Handle(", "const EventType", `const Topic = "adverts"`,
		`"github.com/me/svc/core/advert"`, "reg.Register[advert.Created](q, EventType, opt)",
		"outbox.Handler(pub, Topic)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("event route missing %q:\n%s", want, src)
		}
	}
}

// The event type drops the domain prefix of the event name, so it reads as
// widget.Created; a name that is only the domain names no event.
func TestEventTypeName(t *testing.T) {
	tests := []struct {
		name, core, want string
	}{
		{"widget-created", "widget", "Created"},
		{"order-line-paid", "order-line", "Paid"},
		{"orderLinePaid", "order_line", "Paid"},
		{"order-paid", "widget", "OrderPaid"},
	}
	for _, tc := range tests {
		got, err := eventTypeName(splitWords(tc.name), splitWords(tc.core))
		if err != nil || got != tc.want {
			t.Errorf("eventTypeName(%q, %q) = %q, %v; want %q", tc.name, tc.core, got, err, tc.want)
		}
	}
	if _, err := eventTypeName(splitWords("widget"), splitWords("widget")); err == nil {
		t.Error("an event named like its domain must be rejected")
	}
}

// A re-run keeps the files of an event as they are, and a second event gets a
// package of its own.
func TestAddEventIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	opts := addRESTOpts{Dir: dir, Name: "advert-created", Core: "advert"}
	if err := addEvent(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("first addEvent: %v", err)
	}
	route := filepath.Join(dir, "internal/app/events/advertcreated/advertcreated.go")
	src := readFile(t, route)
	if err := os.WriteFile(route, []byte(src+"\n// edited by hand\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := addEvent(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("re-run addEvent: %v", err)
	}
	if got := readFile(t, route); !strings.Contains(got, "edited by hand") {
		t.Errorf("re-run overwrote the route of the event:\n%s", got)
	}
	second := addRESTOpts{Dir: dir, Name: "order-paid", Core: "order"}
	if err := addEvent(&bytes.Buffer{}, second); err != nil {
		t.Fatalf("second addEvent: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "internal/app/events/orderpaid/orderpaid.go")); err != nil {
		t.Errorf("second event package not created: %v", err)
	}
}

func TestAddHTTPClientPlain(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	if err := addHTTPClient(&bytes.Buffer{}, dir, "", "payments", false, false); err != nil {
		t.Fatalf("addHTTPClient: %v", err)
	}

	src := readFile(t, filepath.Join(dir, "internal/clients/payments/payments.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "payments.go", src, parser.AllErrors); err != nil {
		t.Errorf("client does not parse: %v", err)
	}
	for _, want := range []string{"package payments", "httpclient.New(", "httpmw.RetryConfig", "func (c *Client) GetPayments("} {
		if !strings.Contains(src, want) {
			t.Errorf("plain client missing %q:\n%s", want, src)
		}
	}
	// Plain variant must not scaffold any OAuth2 fields.
	if strings.Contains(src, "OAuth2") || strings.Contains(src, "ClientSecret") {
		t.Errorf("plain client must not include OAuth2 wiring:\n%s", src)
	}
}

func TestAddHTTPClientOAuth(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	if err := addHTTPClient(&bytes.Buffer{}, dir, "", "indrive", true, false); err != nil {
		t.Fatalf("addHTTPClient: %v", err)
	}
	src := readFile(t, filepath.Join(dir, "internal/clients/indrive/indrive.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "indrive.go", src, parser.AllErrors); err != nil {
		t.Errorf("oauth client does not parse: %v", err)
	}
	for _, want := range []string{"httpclient.OAuth2Config", "TokenURL", "ClientSecret", "Scopes"} {
		if !strings.Contains(src, want) {
			t.Errorf("oauth client missing %q:\n%s", want, src)
		}
	}
}

func TestAddGRPCTestGeneratesParsableTest(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	if err := addGRPC(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("addGRPC: %v", err)
	}

	if err := addGRPCTest(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("addGRPCTest: %v", err)
	}

	src := readFile(t, filepath.Join(dir, "internal/app/handlers/widgetgrpc/widgetgrpc_test.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "widgetgrpc_test.go", src, parser.AllErrors); err != nil {
		t.Errorf("grpc test does not parse: %v", err)
	}
	for _, want := range []string{
		"package widgetgrpc",
		"grpctest.New(t,",                               // bufconn integration harness
		"status.Code(err), codes.NotFound",              // real gRPC status asserted
		"func TestGRPC_CreateWidget_Unit(",              // unit layer
		"func TestGRPC_GetWidget_NotFound_Integration(", // integration layer
	} {
		if !strings.Contains(src, want) {
			t.Errorf("grpc test missing %q:\n%s", want, src)
		}
	}
}

func TestAddGRPCTestIdempotent(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	dest := filepath.Join(dir, "internal/app/handlers/widgetgrpc/widgetgrpc_test.go")
	if err := addGRPC(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("addGRPC: %v", err)
	}

	if err := addGRPCTest(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("first addGRPCTest: %v", err)
	}
	if err := os.WriteFile(dest, []byte("package widgetgrpc\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := addGRPCTest(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("second addGRPCTest: %v", err)
	}
	if got := readFile(t, dest); !strings.Contains(got, "edited") {
		t.Errorf("re-run overwrote the existing test file:\n%s", got)
	}
}

// add grpc-test extends the handler `add grpc` scaffolds: without it the
// command fails, pointing at add grpc, and writes nothing.
func TestAddGRPCTestRequiresHandler(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	err := addGRPCTest(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"})
	if err == nil || !strings.Contains(err.Error(), "skit add grpc widget") {
		t.Fatalf("addGRPCTest without a handler: err = %v, want a pointer to add grpc", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "internal")); !os.IsNotExist(err) {
		t.Errorf("internal/ written by a failed add grpc-test (stat err: %v)", err)
	}
}

// add rest-test needs the REST module: no core at all, or a gRPC-only entity
// (core without api/), fails with a pointer to add rest and writes nothing.
func TestAddRESTTestRequiresRESTModule(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		want  string
	}{
		{
			name:  "no module",
			setup: func(*testing.T, string) {},
			want:  "no core",
		},
		{name: "gRPC-only entity", setup: func(t *testing.T, dir string) {
			t.Helper()
			if err := addGRPC(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
				t.Fatalf("addGRPC: %v", err)
			}
		}, want: "no api"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeGoMod(t, dir, "github.com/me/svc")
			tc.setup(t, dir)

			err := addRESTTest(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "skit add rest widget") {
				t.Fatalf("addRESTTest: err = %v, want %q and a pointer to add rest", err, tc.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "tests")); !os.IsNotExist(err) {
				t.Errorf("tests/ written by a failed add rest-test (stat err: %v)", err)
			}
		})
	}
}

// After `add rest --no-tests` the precondition holds and rest-test fills in
// the suite.
func TestAddRESTTestAfterRESTModule(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	if err := addREST(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget", NoTests: true}); err != nil {
		t.Fatalf("addREST: %v", err)
	}

	if err := addRESTTest(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("addRESTTest: %v", err)
	}
	for _, f := range []string{"api/widget/handler_test.go", "tests/widget_store_test.go", "tests/widget_test.go"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s not generated: %v", f, err)
		}
	}
}

func TestAddCronNoLockVariant(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	if err := addCron(&bytes.Buffer{}, dir, "", "cleanup", "@every 5m", "none", false); err != nil {
		t.Fatalf("addCron: %v", err)
	}

	src := readFile(t, filepath.Join(dir, "internal/app/crons/cleanup/cleanup.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "cleanup.go", src, parser.AllErrors); err != nil {
		t.Errorf("cron does not parse: %v", err)
	}
	for _, want := range []string{"const Schedule = \"@every 5m\"", "func (c *Cron) run(", "cron.New(", "func (c *Cron) Scheduler("} {
		if !strings.Contains(src, want) {
			t.Errorf("cron missing %q:\n%s", want, src)
		}
	}
	// No-lock variant must not reference the lock package or a guarded tick.
	if strings.Contains(src, "lock.") || strings.Contains(src, "guarded") {
		t.Errorf("no-lock cron must not use lock/guarded:\n%s", src)
	}
}

func TestAddCronPostgresLockVariant(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	if err := addCron(&bytes.Buffer{}, dir, "", "daily-report", "0 3 * * *", "postgres", false); err != nil {
		t.Fatalf("addCron: %v", err)
	}

	src := readFile(t, filepath.Join(dir, "internal/app/crons/dailyreport/dailyreport.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "dailyreport.go", src, parser.AllErrors); err != nil {
		t.Errorf("locked cron does not parse: %v", err)
	}
	for _, want := range []string{"lock.Locker", "func (c *Cron) guarded(", "TryLock(", "0 3 * * *", "go releaseAfter("} {
		if !strings.Contains(src, want) {
			t.Errorf("postgres-lock cron missing %q:\n%s", want, src)
		}
	}
}

// @every counts from the start of each replica: a lock cannot make it fire
// once per tick, so the generator refuses the pair.
func TestAddCronLockRefusesEvery(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	err := addCron(&bytes.Buffer{}, dir, "", "cleanup", "@every 1m", "redis", false)
	if err == nil || !strings.Contains(err.Error(), "@every 1m") {
		t.Fatalf("addCron: want a refusal of @every, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "internal/app/crons/cleanup")); !os.IsNotExist(err) {
		t.Errorf("refused cron must not write files: %v", err)
	}
}

func TestAddCronRedisLockVariant(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	if err := addCron(&bytes.Buffer{}, dir, "", "sync-cache", "@hourly", "redis", false); err != nil {
		t.Fatalf("addCron: %v", err)
	}
	src := readFile(t, filepath.Join(dir, "internal/app/crons/synccache/synccache.go"))
	if _, err := parser.ParseFile(token.NewFileSet(), "synccache.go", src, parser.AllErrors); err != nil {
		t.Errorf("redis-lock cron does not parse: %v", err)
	}
	if !strings.Contains(src, "lock.Locker") || !strings.Contains(src, "guarded") {
		t.Errorf("redis-lock cron missing lock wiring:\n%s", src)
	}
}

func TestAddRESTRejectsBadName(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	if err := addREST(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "1widget"}); err == nil {
		t.Fatal("expected rejection of a name starting with a digit")
	}
}

func TestAddRESTMissingGoMod(t *testing.T) {
	dir := t.TempDir() // no go.mod
	if err := addREST(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err == nil {
		t.Fatal("expected error when go.mod is absent and --module is unset")
	}
}

func TestAddGRPCGeneratesProtoAndParsableHandler(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")

	var out bytes.Buffer
	if err := addGRPC(&out, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("addGRPC: %v", err)
	}

	// The handler is valid, gofmt-clean Go (renderFile runs go/format).
	handlerPath := filepath.Join(dir, "internal/app/handlers/widgetgrpc/widgetgrpc.go")
	src := readFile(t, handlerPath)
	if _, err := parser.ParseFile(token.NewFileSet(), handlerPath, src, parser.AllErrors); err != nil {
		t.Errorf("handler does not parse: %v", err)
	}
	for _, want := range []string{
		"package widgetgrpc",
		`widgetv1 "github.com/me/svc/gen/widget/v1"`,
		`widgetcore "github.com/me/svc/core/widget"`,
		"widgetv1.UnimplementedWidgetServiceServer",
		"func (h *Handler) CreateWidget(",
		"func (h *Handler) ListWidgets(",
		"widgetv1.CreateWidgetResponse_builder{Widget: toProto(item)}.Build()",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("handler missing %q:\n%s", want, src)
		}
	}

	// The proto carries the editions contract and the service.
	proto := readFile(t, filepath.Join(dir, "proto/widget/v1/widget.proto"))
	for _, want := range []string{
		"edition = \"2023\";",
		"package widget.v1;",
		`option go_package = "github.com/me/svc/gen/widget/v1;widgetv1";`,
		"service WidgetService {",
		"rpc CreateWidget(CreateWidgetRequest) returns (CreateWidgetResponse) {",
		"rpc ListWidgets(ListWidgetsRequest) returns (ListWidgetsResponse) {",
		"repeated Widget widgets = 1;",
		// gRPC-gateway REST mapping + protovalidate field constraints.
		`import "google/api/annotations.proto";`,
		`import "buf/validate/validate.proto";`,
		`post: "/v1/widgets"`,
		`get: "/v1/widgets/{id}"`,
		"(buf.validate.field).string.uuid = true",
		// page_size is bounded by what page.New returns: a larger one would be
		// cut silently, and a client that takes a short page for the last one
		// would stop listing early.
		"int32 page_size = 2 [(buf.validate.field).int32 = {gte: 0, lte: " +
			strconv.Itoa(page.MaxRowsPerPage) + "}];",
	} {
		if !strings.Contains(proto, want) {
			t.Errorf("proto missing %q:\n%s", want, proto)
		}
	}

	// The entity-agnostic bootstrap (server grpc wiring + docs package) is
	// generated alongside the module.
	for _, f := range []string{
		"internal/app/server/grpc.go",
		"internal/app/docs/docs.go",
	} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("bootstrap file %s not generated: %v", f, err)
		}
	}

	// No core/widget yet, so the Core + store (+ mocks package) is generated
	// from the shared rest templates with grpcData — every file must parse.
	for _, f := range []string{
		"core/widget/core.go",
		"core/widget/model.go",
		"core/widget/filter.go",
		"core/widget/order.go",
		"core/widget/widgetdb/widgetdb.go",
		"core/widget/widgetdb/model.go",
		"core/widget/widgetdb/order.go",
		"core/widget/widgetdb/filter.go",
		"core/widget/mocks/doc.go",
	} {
		path := filepath.Join(dir, f)
		src := readFile(t, path)
		if _, err := parser.ParseFile(token.NewFileSet(), path, src, parser.AllErrors); err != nil {
			t.Errorf("%s does not parse: %v", f, err)
		}
	}
	// gRPC-only: no REST transport.
	if _, err := os.Stat(filepath.Join(dir, "api/widget")); !os.IsNotExist(err) {
		t.Errorf("api/widget generated by add grpc (stat err: %v)", err)
	}
	// The next steps carry the migration and the Core-only deps wiring.
	got := out.String()
	for _, want := range []string{
		"CREATE TABLE widgets",
		"WidgetCore dim.Provider[*widget.Core]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("next steps missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "WidgetHandler") {
		t.Errorf("next steps mention the REST handler:\n%s", got)
	}
}

// An existing core/<pkg> (from `add rest`, or hand-written) is adapted as is:
// add grpc writes nothing into it and prints no core/migration step.
func TestAddGRPCKeepsExistingCore(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	custom := filepath.Join(dir, "core", "widget", "custom.go")
	const body = "// hand-written\npackage widget\n"
	if err := os.MkdirAll(filepath.Dir(custom), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(custom, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := addGRPC(&out, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("addGRPC: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "core/widget/core.go")); !os.IsNotExist(err) {
		t.Errorf("core/widget/core.go generated into an existing core (stat err: %v)", err)
	}
	if got := readFile(t, custom); got != body {
		t.Errorf("custom.go changed:\n%s", got)
	}
	if strings.Contains(out.String(), "CREATE TABLE") {
		t.Errorf("next steps print a migration for an existing core:\n%s", out.String())
	}
}

func TestAddGRPCMultiwordNaming(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	if err := addGRPC(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "order-line"}); err != nil {
		t.Fatalf("addGRPC: %v", err)
	}
	proto := readFile(t, filepath.Join(dir, "proto/orderline/v1/orderline.proto"))
	// snake field pascalizes back to the Go type OrderLine in the generated code.
	if !strings.Contains(proto, "OrderLine order_line = 1;") {
		t.Errorf("proto singular field not snake_case:\n%s", proto)
	}
	if !strings.Contains(proto, "service OrderLineService {") {
		t.Errorf("proto service name wrong:\n%s", proto)
	}
}

func TestAddGRPCRefusesExistingFiles(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	if err := addGRPC(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err != nil {
		t.Fatalf("first addGRPC: %v", err)
	}
	if err := addGRPC(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err == nil {
		t.Fatal("expected addGRPC to refuse overwriting existing files")
	}
}

// A refused run writes nothing: the overwrite check runs before the Core is
// generated, so an existing .proto alone must not leave a fresh core/ behind.
func TestAddGRPCRefusalWritesNothing(t *testing.T) {
	dir := t.TempDir()
	writeGoMod(t, dir, "github.com/me/svc")
	proto := filepath.Join(dir, "proto", "widget", "v1", "widget.proto")
	if err := os.MkdirAll(filepath.Dir(proto), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proto, []byte("edition = \"2023\";\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := addGRPC(&bytes.Buffer{}, addRESTOpts{Dir: dir, Name: "widget"}); err == nil {
		t.Fatal("expected addGRPC to refuse an existing .proto")
	}
	if _, err := os.Stat(filepath.Join(dir, "core")); !os.IsNotExist(err) {
		t.Errorf("core/ written by a refused run (stat err: %v)", err)
	}
}
