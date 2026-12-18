// Package lock provides distributed mutual exclusion for work that must run on
// at most one replica at a time — most often a scheduled job (see the cron
// package and `skit add cron --lock`). A Locker hands out a short-lived,
// best-effort lock keyed by a name; the holder does the work and releases it.
//
// # Backends
//
// Each backend is a subpackage, so a service carries only the client of the
// one it uses:
//   - lockpg: Postgres advisory locks, with the database the service has;
//   - lockredis: Redis keys with a ttl.
//
// # Usage
//
// TryLock never blocks: it takes the lock now or reports it is held
// elsewhere. A caller that misses the lock skips this round rather than
// waits — the right behavior for periodic jobs:
//
//	locker := lockpg.New(db, log) // or lockredis.New(client, log)
//
//	release, ok, err := locker.TryLock(ctx, "report", time.Minute)
//	if err != nil {
//	    return err // the store is unreachable: the lock may be free or not
//	}
//	if !ok {
//	    return nil // another replica runs the job
//	}
//	defer release()
//	return runReport(ctx)
//
// A periodic job that ends quickly keeps the lock a while longer, until the
// ticks of the other replicas are past: released at once, it lets a replica
// whose tick fires a moment later run the job again. The template of
// `skit add cron --lock` does so.
package lock
