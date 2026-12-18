package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/matryer/is"

	"github.com/assanoff/skit/closer"
	"github.com/assanoff/skit/dim"
	"github.com/assanoff/skit/worker"
)

// blockingRunnable runs until its context is canceled.
type blockingRunnable struct{ name string }

func (b blockingRunnable) Name() string { return b.name }
func (b blockingRunnable) Start(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}
func (b blockingRunnable) Stop(context.Context) error { return nil }

func TestRunReturnsNilOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // canceled before Run starts: it supervises, sees Done, drains cleanly.

	err := Run(ctx, RunConfig{ShutdownTimeout: time.Second}, blockingRunnable{"a"}, blockingRunnable{"b"})
	if err != nil {
		t.Fatalf("Run = %v, want nil on ctx-driven shutdown", err)
	}
}

func TestRunCommandRunsSubsetThenFn(t *testing.T) {
	type deps struct{ steps []string }
	d := &deps{}

	inits := []Initializer[deps]{
		func(d *deps) (dim.CleanupFunc, error) {
			d.steps = append(d.steps, "store")
			return nil, nil
		},
	}

	ctx := t.Context()

	var fnRan bool
	err := RunCommand(ctx, CommandConfig{}, d, inits, func(ctx context.Context, d *deps) error {
		fnRan = true
		d.steps = append(d.steps, "fn")
		return nil
	})
	if err != nil {
		t.Fatalf("RunCommand: %v", err)
	}
	if !fnRan {
		t.Fatal("fn did not run")
	}
	if len(d.steps) != 2 || d.steps[0] != "store" || d.steps[1] != "fn" {
		t.Fatalf("steps = %v, want [store fn]", d.steps)
	}
}

func TestRunCommandStopsWhenInitFails(t *testing.T) {
	type deps struct{}
	boom := errors.New("init boom")

	inits := []Initializer[deps]{
		func(*deps) (dim.CleanupFunc, error) { return nil, boom },
	}

	called := false
	err := RunCommand(context.Background(), CommandConfig{}, &deps{}, inits,
		func(context.Context, *deps) error { called = true; return nil })

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if called {
		t.Fatal("fn must not run when init fails")
	}
}

// Run releases the resources of its own closer.
func TestRunOwnCloser(t *testing.T) {
	is := is.New(t)
	c := closer.New()
	var closed bool
	c.Add(func() error {
		closed = true
		return nil
	})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	is.NoErr(Run(ctx, RunConfig{Closer: c}, blockingRunnable{"a"}))
	is.True(closed)
}

// RunCommand registers the cleanups of its initializers with its own closer
// and releases them after fn, on every run: the global closer closes once a
// process, so a second run with it would release nothing.
func TestRunCommandOwnCloser(t *testing.T) {
	is := is.New(t)
	type deps struct{}
	var steps []string
	inits := []Initializer[deps]{
		func(*deps) (dim.CleanupFunc, error) {
			return func() error {
				steps = append(steps, "cleanup")
				return nil
			}, nil
		},
	}
	fn := func(context.Context, *deps) error {
		steps = append(steps, "fn")
		return nil
	}

	for range 2 {
		cfg := CommandConfig{Closer: closer.New()}
		is.NoErr(RunCommand(t.Context(), cfg, &deps{}, inits, fn))
	}
	is.Equal(steps, []string{"fn", "cleanup", "fn", "cleanup"})
}

var _ worker.Runnable = blockingRunnable{}
