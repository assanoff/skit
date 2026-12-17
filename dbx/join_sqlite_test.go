package dbx_test

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/matryer/is"

	"github.com/assanoff/skit/dbx"
)

// begin opens a transaction on the pool of db the way code outside dbx does.
func begin(t *testing.T, db *dbx.DB) *sql.Tx {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	return tx
}

// The writes through a joined transaction commit and roll back with it, by
// the hand of the code that opened it; WithinTran over it ends nothing.
func TestJoinEndsWithOwner(t *testing.T) {
	is := is.New(t)
	ctx := t.Context()
	db := openKV(t)

	owned := begin(t, db)
	is.NoErr(insert(ctx, db.Join(owned), 1))
	is.NoErr(owned.Rollback())
	is.Equal(count(t, db), 0)

	owned = begin(t, db)
	err := dbx.WithinTran(ctx, discard, db.Join(owned), func(tx *dbx.Tx) error {
		return insert(ctx, tx, 2)
	})
	is.NoErr(err)
	is.Equal(count(t, db), 0) // WithinTran joined and did not commit
	is.NoErr(owned.Commit())
	is.Equal(count(t, db), 1)
}

// A joined transaction queries as the pool does: its driver, its struct
// mapping and its Classifier. The bind style of Postgres is covered by
// TestSchedulerInJoinedTran of package queue.
func TestJoinQueriesAsPool(t *testing.T) {
	is := is.New(t)
	ctx := t.Context()
	db := openKV(t)
	tx := db.Join(begin(t, db))

	is.Equal(tx.DriverName(), db.DriverName())
	is.NoErr(insert(ctx, tx, 7))

	type row struct {
		K int `db:"k"`
	}
	got, err := dbx.NamedQueryOne[row](ctx, tx, `SELECT k FROM kv WHERE k = :k`, map[string]any{"k": 7})
	is.NoErr(err)
	is.Equal(got, row{K: 7})
	_, err = dbx.QueryOne[row](ctx, tx, `SELECT k FROM kv WHERE k = 8`)
	is.True(errors.Is(err, dbx.ErrDBNotFound))
	err = insert(ctx, tx, 7)
	is.True(errors.Is(err, dbx.ErrDBDuplicatedEntry))
}
