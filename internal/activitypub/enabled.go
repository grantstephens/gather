package activitypub

import (
	"strings"

	"github.com/pocketbase/pocketbase/core"
)

// Enabled reports whether the admin has federation switched on (settings
// ap_enabled). Routes, background jobs and event hooks check it, so turning it
// off takes the whole instance off the Fediverse and Mobilizon. A missing
// settings record counts as off.
func Enabled(app core.App) bool {
	rec, err := app.FindFirstRecordByFilter("settings", "id != ''")
	return err == nil && rec.GetBool("ap_enabled")
}

// GateMiddleware answers 404 on every ActivityPub endpoint (/ap/... and
// webfinger) while federation is off, so the instance can't be discovered,
// followed or sent activities.
func GateMiddleware(app core.App) func(*core.RequestEvent) error {
	return func(re *core.RequestEvent) error {
		p := re.Request.URL.Path
		if (strings.HasPrefix(p, "/ap/") || p == "/.well-known/webfinger") && !Enabled(app) {
			return re.NotFoundError("ActivityPub is not enabled on this instance", nil)
		}
		return re.Next()
	}
}
