// Package lockredis is the lock.Locker of Redis: SET NX PX, and a release that
// deletes the key only while it still holds the random token of its holder. The
// ttl bounds how long a crashed holder blocks the others, so keep it above the
// time the guarded work takes; the token keeps one holder from freeing the lock
// of another that took it after the ttl.
//
//	locker := lockredis.New(client, log)
package lockredis
