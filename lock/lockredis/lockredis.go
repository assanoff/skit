package lockredis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/assanoff/skit/lock"
)

// Locker is the lock.Locker of Redis. It acquires with SET key token NX PX ttl
// and releases with a Lua script that deletes the key only while it still holds
// this holder's token — the classic Redlock single-instance release.
type Locker struct {
	client redis.Cmdable
	log    *slog.Logger
}

// New builds a Redis Locker over client (a *redis.Client or
// *redis.ClusterClient). log may be nil.
func New(client redis.Cmdable, log *slog.Logger) *Locker {
	if log == nil {
		log = slog.Default()
	}
	return &Locker{client: client, log: log}
}

var _ lock.Locker = (*Locker)(nil)

// releaseScript deletes the key iff its value still equals the holder's token.
// Returns 1 if it deleted, 0 if the token no longer matched (already expired or
// retaken).
var releaseScript = redis.NewScript(`
if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
else
	return 0
end`)

// TryLock runs SET key token NX PX ttl. ok==false means the key already exists
// (another holder). ttl must be > 0; it bounds how long a crashed holder blocks
// others.
func (l *Locker) TryLock(ctx context.Context, key string, ttl time.Duration) (lock.Release, bool, error) {
	if ttl <= 0 {
		return noopRelease, false, fmt.Errorf("lockredis: ttl must be > 0, got %s", ttl)
	}

	token, err := newToken()
	if err != nil {
		return noopRelease, false, err
	}

	ok, err := l.client.SetNX(ctx, key, token, ttl).Result()
	if err != nil {
		return noopRelease, false, fmt.Errorf("lockredis: SET NX: %w", err)
	}
	if !ok {
		return noopRelease, false, nil // held elsewhere
	}

	release := func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := releaseScript.Run(rctx, l.client, []string{key}, token).Err(); err != nil && !errors.Is(err, redis.Nil) {
			l.log.WarnContext(rctx, "lockredis: release failed", "key", key, "err", err)
		}
	}
	return release, true, nil
}

// newToken returns a random 128-bit hex token uniquely identifying a lock holder.
func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("lockredis: generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// noopRelease is returned whenever a lock was not acquired.
func noopRelease() {}
