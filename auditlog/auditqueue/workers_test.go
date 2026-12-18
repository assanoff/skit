package auditqueue_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/matryer/is"

	"github.com/assanoff/skit/auditlog"
	"github.com/assanoff/skit/auditlog/auditqueue"
	"github.com/assanoff/skit/auditlog/audittest"
	"github.com/assanoff/skit/dbtest"
	"github.com/assanoff/skit/dbx"
	"github.com/assanoff/skit/queue"
	"github.com/assanoff/skit/worker"
)

// notifying is the store in memory that reports each saved entry on saved.
type notifying struct {
	*audittest.Store

	saved chan auditlog.AuditLog
}

func (s notifying) Save(ctx context.Context, al auditlog.AuditLog) error {
	if err := s.Store.Save(ctx, al); err != nil {
		return err
	}
	s.saved <- al
	return nil
}

// The workers write the entries Record scheduled through the core.
func TestWorkersRecord(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	pg := dbtest.NewPostgres(ctx, t, dbtest.Config{})
	q := queue.NewPG(log, pg.DB)
	is.NoErr(q.EnsureSchema(ctx))

	rec := auditqueue.NewRecorder(q, log)
	for _, name := range []string{"gear", "big gear"} {
		rec.Record(ctx, auditlog.NewAuditLog{
			ModelType: "widget", ModelID: "w-1", CreatedBy: "ann",
			Payload: map[string]string{"name": name},
		})
	}

	store := notifying{Store: audittest.NewStore(), saved: make(chan auditlog.AuditLog, 2)}
	runWorkers(t, q, store)

	var names []string
	for range 2 {
		al := <-store.saved
		is.Equal(al.CreatedBy, "ann")
		var w struct {
			Name string `json:"name"`
		}
		is.NoErr(json.Unmarshal(al.Payload, &w))
		names = append(names, w.Name)
	}

	slices.Sort(names) // the workers may take the tasks in any order
	is.Equal(names, []string{"big gear", "gear"})
	vers, err := store.Versions(ctx, "widget", "w-1")
	is.NoErr(err)
	is.Equal(vers, []int{1, 2}) // two versions of the model
}

// A payload the core refuses goes to the dead letters at once: no retry turns
// it into an object.
func TestWorkersDeadLetterRefusedPayload(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	pg := dbtest.NewPostgres(ctx, t, dbtest.Config{})
	q := queue.NewPG(log, pg.DB)
	is.NoErr(q.EnsureSchema(ctx))
	auditqueue.NewRecorder(q, log).Record(ctx, auditlog.NewAuditLog{
		ModelType: "widget", ModelID: "w-1", Payload: []string{"gear"},
	})

	store := audittest.NewStore()
	runWorkers(t, q, store)

	const deadQuery = `SELECT count(*) FROM queue_tasks WHERE done_at IS NOT NULL`
	dead := 0
	for range 300 {
		var err error
		dead, err = dbx.QueryOne[int](ctx, pg.DB, deadQuery)
		is.NoErr(err)
		if dead > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	is.Equal(dead, 1)
	_, err := store.QueryLastByModelID(ctx, "widget", "w-1")
	is.True(errors.Is(err, auditlog.ErrNotFound)) // nothing recorded
}

// runWorkers runs the workers of q over a core on store until the test ends.
func runWorkers(t *testing.T, q *queue.PG, store auditlog.Store) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	workers, err := auditqueue.NewWorkers(q, auditlog.NewCore(log, store), log,
		auditqueue.WorkerConfig{Interval: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	g := worker.NewGroup(log, worker.GroupConfig{ShutdownTimeout: time.Second})
	g.Add(workers...)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- g.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}
