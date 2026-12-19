package app

import (
	"github.com/assanoff/skit/closer"
	"github.com/assanoff/skit/dim"
)

// Initializer builds and assigns one dependency onto the container D, returning
// an optional cleanup. It is the unit of the assembly pattern: a Deps container
// of lazy dim.Provider fields plus an ordered slice of Initializers. A typical
// initializer assigns a provider and returns the resource's cleanup:
//
//	func initStore(d *Deps) (dim.CleanupFunc, error) {
//		var cleanup dim.CleanupFunc
//		d.DB, cleanup = dim.NewResource("DB", postgres.Resource(pg.Config{...}))
//		return cleanup, nil // closes the pool if it was opened
//	}
//
// D is the application's own dependency container — the SDK stays agnostic of
// its shape.
type Initializer[D any] func(*D) (dim.CleanupFunc, error)

// InitDeps runs each initializer in order against d, registering every non-nil
// cleanup with the global closer so resources are released in LIFO order on
// shutdown (pair it with a deferred closer.CloseSync in your serve command). It
// stops at the first error and returns it; cleanups already registered still run
// when the caller closes.
//
// An initializer that resolves a dim provider panics when the provider cannot
// build (that is how dim reports a failed factory), and InitDeps lets the
// panic go on: only the deferred CloseSync then releases what the initializers
// before it registered.
//
// This is the reusable form of the per-app InitDeps loop: declare a
// []app.Initializer[Deps] and call app.InitDeps(&deps, inits).
func InitDeps[D any](d *D, inits []Initializer[D]) error {
	return InitDepsWith(nil, d, inits)
}

// InitDepsWith is InitDeps that registers the cleanups with c, the global
// closer when c is nil; the caller releases them by closing that closer.
func InitDepsWith[D any](c *closer.Closer, d *D, inits []Initializer[D]) error {
	add, _ := closing(c)
	return initDeps(d, inits, add)
}

// closing returns Add and CloseSync of c, or of the global closer when c is
// nil.
func closing(c *closer.Closer) (add func(func() error), closeSync func() error) {
	if c == nil {
		return closer.Add, closer.CloseSync
	}
	return c.Add, c.CloseSync
}

// initDeps is the registrar-injectable core, kept separate so tests can observe
// cleanup registration without touching the global closer.
func initDeps[D any](d *D, inits []Initializer[D], register func(func() error)) error {
	for _, fn := range inits {
		cleanup, err := fn(d)
		if err != nil {
			return err
		}
		if cleanup != nil {
			register(cleanup)
		}
	}
	return nil
}
