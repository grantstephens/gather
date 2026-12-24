// Package background tracks the work an app does outside a request, so that a
// site can be closed without pulling its database from under it.
package background

import (
	"sync"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/routine"
)

func group(app core.App) *sync.WaitGroup {
	return app.Store().GetOrSet("gather.background", func() any { return &sync.WaitGroup{} }).(*sync.WaitGroup)
}

// Go runs f in a new goroutine that Wait waits for. A panic in f is logged
// rather than ending the process.
func Go(app core.App, f func()) { routine.FireAndForget(f, group(app)) }

// Tracked wraps a function something else runs, such as a cron job, so that
// Wait waits for it.
func Tracked(app core.App, f func()) func() {
	wg := group(app)
	return func() {
		wg.Add(1)
		defer wg.Done()
		f()
	}
}

// Wait blocks until the app's background work has finished. Call it once
// nothing can start more.
func Wait(app core.App) { group(app).Wait() }
