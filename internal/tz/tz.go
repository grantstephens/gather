// Package tz records which zone an app's events happen in. A process can serve
// several apps, so the zone belongs to the app rather than to the process.
package tz

import (
	"time"

	"github.com/pocketbase/pocketbase/core"
)

const key = "gather.timezone"

// Set records the zone app's events happen in.
func Set(app core.App, loc *time.Location) { app.Store().Set(key, loc) }

// Lookup returns the zone given to Set.
func Lookup(app core.App) (*time.Location, bool) {
	loc, ok := app.Store().Get(key).(*time.Location)
	return loc, ok
}

// Of returns the app's zone, or the process zone when none was set.
func Of(app core.App) *time.Location {
	if loc, ok := Lookup(app); ok {
		return loc
	}
	return time.Local
}
