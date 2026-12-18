package lockredis_test

import (
	"context"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/assanoff/skit/lock/lockredis"
)

// Redis takes the lock with SET NX PX: the ttl frees it when the holder
// crashes, so keep it above the time the work takes.
func Example() {
	ctx := context.Background()
	log := slog.Default()
	client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
	defer func() { _ = client.Close() }()
	locker := lockredis.New(client, log)

	release, ok, err := locker.TryLock(ctx, "reindex", 10*time.Minute)
	if err != nil || !ok {
		return
	}
	defer release()
	log.InfoContext(ctx, "reindexing")
}
