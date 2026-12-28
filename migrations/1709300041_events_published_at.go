package migrations

import (
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
	"github.com/pocketbase/pocketbase/tools/types"
)

// published_at records that an event has been public at least once, which its
// status no longer says after it is cancelled. hooks.RegisterModerationHooks
// sets it from here on.
func init() {
	m.Register(func(app core.App) error {
		events, err := app.FindCollectionByNameOrId("events")
		if err != nil {
			return err
		}
		if events.Fields.GetByName("published_at") == nil {
			events.Fields.Add(&core.DateField{Name: "published_at", Hidden: true})
			if err := app.Save(events); err != nil {
				return err
			}
		}
		// Events older than the created field have none, so those get now. A
		// cancelled event was public if its post went out.
		for _, query := range []string{
			"UPDATE events SET published_at = COALESCE(NULLIF(created, ''), {:now}) WHERE status = 'published' AND published_at = ''",
			"UPDATE events SET published_at = ap_posted_at WHERE status = 'cancelled' AND ap_posted_at != '' AND published_at = ''",
		} {
			if _, err := app.DB().NewQuery(query).Bind(dbx.Params{"now": types.NowDateTime().String()}).Execute(); err != nil {
				return err
			}
		}
		return nil
	}, func(app core.App) error {
		events, err := app.FindCollectionByNameOrId("events")
		if err != nil {
			return err
		}
		events.Fields.RemoveByName("published_at")
		return app.Save(events)
	})
}
