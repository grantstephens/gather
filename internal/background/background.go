// Package background tracks the work an app does outside a request, so that a
// site can be closed without pulling its database from under it.
package background

import (
	"context"
	"sync"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/routine"
)

type state struct {
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

func of(app core.App) *state {
	return app.Store().GetOrSet("gather.background", func() any {
		s := &state{}
		s.ctx, s.cancel = context.WithCancel(context.Background())
		return s
	}).(*state)
}

// Go runs f in a new goroutine that Wait waits for. A panic in f is logged
// rather than ending the process.
func Go(app core.App, f func()) { routine.FireAndForget(f, &of(app).wg) }

// Tracked wraps a function something else runs, such as a cron job, so that
// Wait waits for it.
func Tracked(app core.App, f func()) func() {
	wg := &of(app).wg
	return func() {
		wg.Add(1)
		defer wg.Done()
		f()
	}
}

// Context is cancelled by Cancel. Long-running work should stop when it is.
func Context(app core.App) context.Context { return of(app).ctx }

// Cancel tells background work that the app is closing.
func Cancel(app core.App) { of(app).cancel() }

// Wait blocks until the app's background work has finished. Call it once
// nothing can start more.
func Wait(app core.App) { of(app).wg.Wait() }

// WaitTimeout is Wait that gives up after d. It reports whether the work
// finished.
func WaitTimeout(app core.App, d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		Wait(app)
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}
