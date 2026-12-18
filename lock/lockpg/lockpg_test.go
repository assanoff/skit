package lockpg_test

import (
	"context"
	"testing"

	"github.com/assanoff/skit/dbtest"
	"github.com/assanoff/skit/lock/internal/locktest"
	"github.com/assanoff/skit/lock/lockpg"
)

func TestLocker(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires docker")
	}
	ctx := context.Background()
	pg := dbtest.NewPostgres(ctx, t, dbtest.Config{})
	locktest.Contract(t, lockpg.New(pg.DB, nil))
}
