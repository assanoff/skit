package auditpg_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/matryer/is"

	"github.com/assanoff/skit/auditlog"
	"github.com/assanoff/skit/auditlog/auditpg"
	"github.com/assanoff/skit/dbtest"
	"github.com/assanoff/skit/dbx"
)

// TestStore checks the auditlog.Store contract on Postgres: what audittest
// does in memory, the store does in the audit_log table.
func TestStore(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}

	is := is.New(t)
	ctx := context.Background()

	pg := dbtest.NewPostgres(ctx, t, dbtest.Config{})
	store := auditpg.NewStore(slog.New(slog.DiscardHandler), pg.DB)
	is.NoErr(store.EnsureSchema(ctx)) // the audit_log table must exist
	is.NoErr(store.EnsureSchema(ctx)) // a second run must be a no-op

	at := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	save := func(typ, id string, ver int, payload string) error {
		return store.Save(ctx, auditlog.AuditLog{
			ModelType: typ,
			ModelID:   id,
			Version:   ver,
			Method:    "PUT",
			Path:      "/widgets/" + id,
			Payload:   []byte(payload),
			CreatedAt: at,
			CreatedBy: "ann",
		})
	}
	for ver, p := range []int{10, 12, 15} {
		is.NoErr(save("widget", "w-1", ver+1, fmt.Sprintf(`{"price":%d}`, p)))
	}
	is.NoErr(save("widget", "w-2", 1, `{"price":7}`))
	is.NoErr(save("order", "o-1", 1, `{"total":3}`))

	t.Run("duplicate version", func(t *testing.T) {
		is := is.New(t)
		err := save("widget", "w-1", 2, `{"price":99}`)
		is.True(errors.Is(err, dbx.ErrDBDuplicatedEntry)) // so Core.Create retries
	})

	t.Run("last", func(t *testing.T) {
		is := is.New(t)
		last, err := store.QueryLastByModelID(ctx, "widget", "w-1")
		is.NoErr(err)
		is.True(last.ID > 0) // assigned by the database
		is.Equal(last.Version, 3)
		is.Equal(last.ModelType, "widget")
		is.Equal(last.ModelID, "w-1")
		is.Equal(last.Method, "PUT")
		is.Equal(last.Path, "/widgets/w-1")
		is.Equal(price(t, last.Payload), 15)
		is.True(last.CreatedAt.Equal(at))
		is.Equal(last.CreatedBy, "ann")

		_, err = store.QueryLastByModelID(ctx, "widget", "w-9")
		is.True(errors.Is(err, auditlog.ErrNotFound))
	})

	t.Run("history", func(t *testing.T) {
		is := is.New(t)
		hist, err := store.QueryHistoryByModelID(ctx, "widget", "w-1")
		is.NoErr(err)
		is.Equal(len(hist), 3)
		for i, al := range hist {
			is.Equal(al.Version, i+1) // ascending
		}

		hist, err = store.QueryHistoryByModelID(ctx, "widget", "w-9")
		is.NoErr(err)
		is.Equal(len(hist), 0)
	})

	t.Run("by version", func(t *testing.T) {
		is := is.New(t)
		al, err := store.QueryModelByVersion(ctx, "widget", "w-1", 2)
		is.NoErr(err)
		is.Equal(price(t, al.Payload), 12)

		_, err = store.QueryModelByVersion(ctx, "widget", "w-1", 9)
		is.True(errors.Is(err, auditlog.ErrNotFound))
	})

	t.Run("over threshold", func(t *testing.T) {
		is := is.New(t)
		refs, err := store.OverThreshold(ctx, 1, 10)
		is.NoErr(err)
		is.Equal(refs, []auditlog.ModelRef{{ModelType: "widget", ModelID: "w-1", Versions: 3}})

		refs, err = store.OverThreshold(ctx, 0, 1)
		is.NoErr(err)
		is.Equal(len(refs), 1) // the limit holds
		is.Equal(refs[0].ModelID, "w-1")
	})

	// Postgres rewrites the numbers of a JSONB column, 1e+21 without its
	// exponent: the same snapshot must still compare equal.
	t.Run("numbers", func(t *testing.T) {
		is := is.New(t)
		core := auditlog.NewCore(nil, store)
		create := func(payload string) int {
			al, err := core.Create(ctx, auditlog.NewAuditLog{
				ModelType: "account", ModelID: "a-1", Payload: jsontext.Value(payload),
			})
			is.NoErr(err)
			return al.Version
		}

		const numbers = `"sum":1.50,"big":1e+21,"long":1.2345678901234567891e+21`
		is.Equal(create(`{"id":9007199254740992,`+numbers+`}`), 1)
		is.Equal(create(`{"id":9007199254740992,`+numbers+`}`), 0) // unchanged
		is.Equal(create(`{"id":9007199254740993,`+numbers+`}`), 2)
	})

	t.Run("delete versions", func(t *testing.T) {
		is := is.New(t)
		n, err := store.DeleteVersions(ctx, "widget", "w-2", nil)
		is.NoErr(err)
		is.Equal(n, 0)

		n, err = store.DeleteVersions(ctx, "widget", "w-1", []int{1, 3, 9})
		is.NoErr(err)
		is.Equal(n, 2) // version 9 does not exist
		vers, err := store.Versions(ctx, "widget", "w-1")
		is.NoErr(err)
		is.Equal(vers, []int{2})
	})
}

// price decodes the price of a widget payload; Postgres reformats JSONB, so
// the bytes are not compared.
func price(t *testing.T, payload []byte) int {
	t.Helper()
	var w struct {
		Price int `json:"price"`
	}
	if err := json.Unmarshal(payload, &w); err != nil {
		t.Fatalf("decode payload %s: %v", payload, err)
	}
	return w.Price
}

// Two transactions write the next version of one model at once. The one that
// loses the race writes the version after in its own transaction: the taken
// version does not abort it, and its change is not lost.
func TestCreateRaceInTran(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}
	is := is.New(t)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	pg := dbtest.NewPostgres(ctx, t, dbtest.Config{})
	is.NoErr(auditpg.NewStore(log, pg.DB).EnsureSchema(ctx))
	create := func(tx *dbx.Tx, price int) error {
		core := auditlog.NewCore(log, auditpg.NewStore(log, tx))
		_, err := core.Create(ctx, auditlog.NewAuditLog{
			ModelType: "widget", ModelID: "w-1", Payload: map[string]any{"price": price},
		})
		return err
	}

	aWrote, bDone := make(chan struct{}), make(chan error, 1)
	go func() {
		bDone <- dbx.WithinTran(ctx, log, pg.DB, func(tx *dbx.Tx) error {
			<-aWrote
			return create(tx, 20) // sees no version yet: inserts v1 and waits for A
		})
	}()
	is.NoErr(dbx.WithinTran(ctx, log, pg.DB, func(tx *dbx.Tx) error {
		if err := create(tx, 10); err != nil {
			return err
		}
		close(aWrote)
		waitForLock(t, pg.DB) // A commits only when B waits on its v1
		return nil
	}))
	is.NoErr(<-bDone)

	hist, err := auditlog.NewCore(log, auditpg.NewStore(log, pg.DB)).
		QueryHistoryByModelID(ctx, "widget", "w-1")
	is.NoErr(err)
	is.Equal(len(hist), 2)
	is.Equal(price(t, hist[0].Payload), 10)
	is.Equal(price(t, hist[1].Payload), 20)
}

// A table built by a migration of the service may hold another unique key: one
// partitioned by created_at must have that column in its key. The store writes
// to it as to the table of Schema.
func TestSaveUnderOtherUniqueKey(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}
	is := is.New(t)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	pg := dbtest.NewPostgres(ctx, t, dbtest.Config{})
	const key = "UNIQUE (model_type, model_id, version)"
	is.True(strings.Contains(auditpg.Schema(), key))
	ddl := strings.Replace(auditpg.Schema(), key, "UNIQUE (model_type, model_id, version, created_at)", 1)
	_, err := pg.DB.ExecContext(ctx, ddl)
	is.NoErr(err)

	core := auditlog.NewCore(log, auditpg.NewStore(log, pg.DB))
	for _, p := range []int{10, 20} {
		_, err := core.Create(ctx, auditlog.NewAuditLog{
			ModelType: "widget", ModelID: "w-1", Payload: map[string]any{"price": p},
		})
		is.NoErr(err)
	}
	vers, err := auditpg.NewStore(log, pg.DB).Versions(ctx, "widget", "w-1")
	is.NoErr(err)
	is.Equal(vers, []int{1, 2})
}

// waitForLock returns when a session of db waits on a lock.
func waitForLock(t *testing.T, db *dbx.DB) {
	t.Helper()
	const q = `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock'`
	for range 500 {
		n, err := dbx.QueryOne[int](t.Context(), db, q)
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no session waits on a lock")
}
