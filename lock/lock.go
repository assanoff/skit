package lock

import (
	"context"
	"time"
)

// Release frees a held lock. It is safe to call exactly once; implementations
// make a best effort and never panic.
type Release func()

// Locker grants best-effort, single-holder locks.
type Locker interface {
	// TryLock attempts to acquire the lock named key without blocking. On
	// success it returns ok==true and a Release to free the lock. If another
	// holder has it, ok==false and Release is a no-op. err is non-nil only on an
	// infrastructure failure (the caller cannot tell whether the lock is free).
	//
	// ttl bounds how long the lock survives a crashed holder; a backend that
	// frees the lock of a crashed holder otherwise may ignore it (see its
	// package). Hold the lock while the guarded work needs it, then Release.
	TryLock(ctx context.Context, key string, ttl time.Duration) (Release, bool, error)
}
