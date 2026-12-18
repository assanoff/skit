package locktest

import (
	"context"
	"testing"
	"time"

	"github.com/matryer/is"

	"github.com/assanoff/skit/lock"
)

// Contract exercises the behavior every lock.Locker must share: one holder at a
// time per key, release frees it, and distinct keys are independent.
func Contract(t *testing.T, lk lock.Locker) {
	t.Helper()
	check := is.New(t)
	ctx := context.Background()
	ttl := time.Minute

	rel1, ok1, err := lk.TryLock(ctx, "job-a", ttl)
	check.NoErr(err)
	check.True(ok1) // first acquire succeeds

	_, ok2, err := lk.TryLock(ctx, "job-a", ttl)
	check.NoErr(err)
	check.True(!ok2) // same key is held -> denied

	relB, okB, err := lk.TryLock(ctx, "job-b", ttl)
	check.NoErr(err)
	check.True(okB) // a different key is independent
	relB()

	rel1() // release job-a

	rel3, ok3, err := lk.TryLock(ctx, "job-a", ttl)
	check.NoErr(err)
	check.True(ok3) // re-acquire after release
	rel3()
}
