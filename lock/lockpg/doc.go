// Package lockpg is the lock.Locker of Postgres: session-scoped advisory locks,
// pg_try_advisory_lock on a dedicated connection. It needs no infrastructure
// beyond the database the service already has. A crashed holder cannot leak a
// lock: Postgres frees it with the connection, so TryLock ignores ttl.
//
//	locker := lockpg.New(db, log)
package lockpg
