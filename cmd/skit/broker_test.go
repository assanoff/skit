package main

import (
	"bytes"
	"cmp"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matryer/is"
)

// scaffoldBroker scaffolds a full service on broker ("" is the default) and
// returns its directory.
func scaffoldBroker(t *testing.T, broker string) string {
	t.Helper()
	is := is.New(t)
	dir := filepath.Join(t.TempDir(), "svc")
	is.NoErr(scaffold(&bytes.Buffer{}, scaffoldOpts{
		Module: "github.com/me/svc", Dir: dir, Full: true, Broker: broker,
	}))
	return dir
}

// --broker picks the broker of the full service: its adapter is named only in
// the broker files of deps and config, and docker compose runs it.
func TestScaffoldFullBroker(t *testing.T) {
	const rmqPkg, kafkaPkg = `"github.com/assanoff/skit/broker/rabbitmq"`, `"github.com/assanoff/skit/broker/kafka"`
	for _, tc := range []struct {
		broker, adapter, other string
		compose, otherCompose  string
		env                    string
	}{
		{"", rmqPkg, kafkaPkg, "image: rabbitmq:", "image: apache/kafka:", "BROKER_HOST="},
		{"rmq", rmqPkg, kafkaPkg, "image: rabbitmq:", "image: apache/kafka:", "BROKER_HOST="},
		{"kafka", kafkaPkg, rmqPkg, "image: apache/kafka:", "image: rabbitmq:", "BROKER_ADDRS="},
	} {
		t.Run(cmp.Or(tc.broker, "default"), func(t *testing.T) {
			is := is.New(t)
			dir := scaffoldBroker(t, tc.broker)
			app := filepath.Join(dir, "internal", "app")

			fset := token.NewFileSet()
			for _, rel := range []string{"deps/broker.go", "config/broker.go", "deps/deps.go", "config/opts.go"} {
				_, err := parser.ParseFile(fset, filepath.Join(app, rel), nil, parser.AllErrors)
				is.NoErr(err) // generated Go parses
			}
			broker := readFile(t, filepath.Join(app, "deps", "broker.go"))
			is.True(strings.Contains(broker, tc.adapter))
			is.True(!strings.Contains(broker, tc.other))
			for _, rel := range []string{"deps/deps.go", "config/opts.go", "server/server.go"} {
				src := readFile(t, filepath.Join(app, rel))
				is.True(!strings.Contains(src, rmqPkg)) // the adapter stays in broker.go
				is.True(!strings.Contains(src, kafkaPkg))
			}

			compose := readFile(t, filepath.Join(dir, "docker-compose.yml"))
			is.True(strings.Contains(compose, tc.compose))
			is.True(!strings.Contains(compose, tc.otherCompose))
			is.True(strings.Contains(readFile(t, filepath.Join(dir, ".env.example")), tc.env))

			// No template of the other broker leaks into the service.
			err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
				rel := strings.TrimPrefix(p, dir)
				is.True(!strings.Contains(rel, "kafka") && !strings.Contains(rel, "rmq"))
				return err
			})
			is.NoErr(err)
		})
	}
}

// --broker belongs to the full service, and only rmq and kafka have adapters:
// anything else is refused before a file is written.
func TestScaffoldBrokerRefused(t *testing.T) {
	is := is.New(t)
	for _, opts := range []scaffoldOpts{
		{Broker: "kafka"},
		{Broker: "nats", Full: true},
	} {
		dir := filepath.Join(t.TempDir(), "svc")
		opts.Module, opts.Dir = "github.com/me/svc", dir
		is.True(scaffold(&bytes.Buffer{}, opts) != nil)
		_, err := os.Stat(dir)
		is.True(os.IsNotExist(err)) // nothing written
	}
}

// Without --broker, add consumer takes the broker of the project; an explicit
// --broker wins. The steps it prints wire a consumer of the broker of the
// project through its BrokerConn.
func TestAddConsumerTakesProjectBroker(t *testing.T) {
	for _, tc := range []struct {
		project, flag, file string
		viaConn             bool
	}{
		{"kafka", "", "x_kafka.go", true},
		{"rmq", "", "x_rmq.go", true},
		{"kafka", "rmq", "x_rmq.go", false},
		{"rmq", "kafka", "x_kafka.go", false},
	} {
		t.Run(tc.project+"-"+cmp.Or(tc.flag, "auto"), func(t *testing.T) {
			is := is.New(t)
			dir := scaffoldBroker(t, tc.project)

			var out bytes.Buffer
			is.NoErr(addConsumer(&out, addRESTOpts{Dir: dir, Name: "x", Broker: tc.flag}))
			_, err := os.Stat(filepath.Join(dir, "internal", "app", "consumers", "x", tc.file))
			is.NoErr(err) // the transport file of the broker chosen
			is.Equal(strings.Contains(out.String(), "Runnable(a.d.BrokerConn(ctx)"), tc.viaConn)
		})
	}
}

// The broker of the service is the one its BrokerConnection names: a service
// may import another adapter beside it, e.g. a Kafka publisher on RabbitMQ.
// A service made before that alias has it from its one adapter import.
func TestProjectBroker(t *testing.T) {
	const (
		rmq   = `"github.com/assanoff/skit/broker/rabbitmq"`
		kafka = `"github.com/assanoff/skit/broker/kafka"`
	)
	for _, tc := range []struct {
		name, src, want string
	}{
		{"rmq", "import " + rmq + "\ntype BrokerConnection = *rabbitmq.Conn", brokerRMQ},
		{"kafka", "import " + kafka + "\ntype BrokerConnection = kafka.Config", brokerKafka},
		{
			"rmq with a kafka publisher",
			"import (\n" + kafka + "\n" + rmq + "\n)\ntype BrokerConnection = *rabbitmq.Conn\nvar _ kafka.Config",
			brokerRMQ,
		},
		{"rmq before the alias", "import " + rmq + "\nvar _ *rabbitmq.Conn", brokerRMQ},
		{"both before the alias", "import (\n" + kafka + "\n" + rmq + "\n)\nvar _ *rabbitmq.Conn\nvar _ kafka.Config", ""},
		{"no broker", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			is := is.New(t)
			dir := t.TempDir()
			deps := filepath.Join(dir, "internal", "app", "deps")
			is.NoErr(os.MkdirAll(deps, 0o750))
			src := "package deps\n" + tc.src + "\n"
			is.NoErr(os.WriteFile(filepath.Join(deps, "broker.go"), []byte(src), 0o600))

			is.Equal(projectBroker(dir), tc.want)
		})
	}
}
