package lockpg

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/assanoff/skit/dbx"
	"github.com/assanoff/skit/internal/pgschema"
	"github.com/assanoff/skit/lock"
)

// Locker is the lock.Locker of Postgres. Each TryLock checks out a dedicated
// connection and holds the lock on it; Release unlocks and returns the
// connection.
type Locker struct {
	db  *dbx.DB
	log *slog.Logger
}

// New builds a Postgres advisory-lock Locker over db. log may be nil.
func New(db *dbx.DB, log *slog.Logger) *Locker {
	if log == nil {
		log = slog.Default()
	}
	return &Locker{db: db, log: log}
}

var _ lock.Locker = (*Locker)(nil)

// TryLock acquires pg_try_advisory_lock(key-hash) on a dedicated connection;
// ttl is ignored. ok==false means another session holds the lock.
func (l *Locker) TryLock(ctx context.Context, key string, _ time.Duration) (lock.Release, bool, error) {
	lockKey := pgschema.Key(key)

	conn, err := l.db.Connx(ctx)
	if err != nil {
		return noopRelease, false, fmt.Errorf("lockpg: acquire connection: %w", err)
	}

	var got bool
	if err := conn.QueryRowxContext(ctx, "SELECT pg_try_advisory_lock($1)", lockKey).Scan(&got); err != nil {
		_ = conn.Close()
		return noopRelease, false, fmt.Errorf("lockpg: pg_try_advisory_lock: %w", err)
	}
	if !got {
		_ = conn.Close() // release the connection; someone else holds the lock
		return noopRelease, false, nil
	}

	// Release must run on the SAME connection that took the lock. Use a fresh
	// context so unlock still runs if the caller's ctx is already canceled.
	release := func() {
		defer func() { _ = conn.Close() }()
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(uctx, "SELECT pg_advisory_unlock($1)", lockKey); err != nil {
			l.log.WarnContext(uctx, "lockpg: pg_advisory_unlock failed", "key", key, "err", err)
		}
	}
	return release, true, nil
}

// noopRelease is returned whenever a lock was not acquired.
func noopRelease() {}
