package hooks

import (
	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/tz"
)

// RegisterTimeZoneHooks tells clients which zone the site's events happen in, as
// time_zone on the settings record, so they can enter and show times in it.
func RegisterTimeZoneHooks(app core.App) {
	app.OnRecordEnrich("settings").BindFunc(func(e *core.RecordEnrichEvent) error {
		// "Local" is not a zone a browser knows
		if name := tz.Of(e.App).String(); name != "Local" {
			e.Record.WithCustomData(true)
			e.Record.Set("time_zone", name)
		}
		return e.Next()
	})
}
