package lockredis_test

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/matryer/is"
	"github.com/redis/go-redis/v9"

	"github.com/assanoff/skit/lock/internal/locktest"
	"github.com/assanoff/skit/lock/lockredis"
)

func TestLocker(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	locktest.Contract(t, lockredis.New(client, nil))
}

func TestRequiresTTL(t *testing.T) {
	is := is.New(t)
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	_, ok, err := lockredis.New(client, nil).TryLock(context.Background(), "k", 0)
	is.True(!ok)        // not acquired
	is.True(err != nil) // ttl <= 0 is rejected
}

func TestExpiresAndReleaseIsFenced(t *testing.T) {
	is := is.New(t)
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	lk := lockredis.New(client, nil)
	ctx := context.Background()

	rel1, ok1, err := lk.TryLock(ctx, "job", 50*time.Millisecond)
	is.NoErr(err)
	is.True(ok1)

	mr.FastForward(60 * time.Millisecond) // lease expires

	// A second holder now grabs it (previous lease gone).
	_, ok2, err := lk.TryLock(ctx, "job", time.Minute)
	is.NoErr(err)
	is.True(ok2)

	// The first holder's Release must NOT free the second holder's lock — the
	// token fence protects it.
	rel1()
	_, ok3, err := lk.TryLock(ctx, "job", time.Minute)
	is.NoErr(err)
	is.True(!ok3) // still held by the second holder
}
