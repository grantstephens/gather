package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// ap_enabled is enforced now (it used to gate only the picks announcement).
// An instance that already has ActivityPub keys has been federating, so switch
// it on there to keep it running until an admin turns it off on purpose.
//
// Also drops three event fields nothing ever wrote or read: ap_id,
// edit_token and parent_event.
func init() {
	m.Register(func(app core.App) error {
		records, err := app.FindAllRecords("settings")
		if err != nil {
			return err
		}
		for _, rec := range records {
			if rec.GetString("ap_private_key") != "" && !rec.GetBool("ap_enabled") {
				rec.Set("ap_enabled", true)
				if err := app.SaveNoValidate(rec); err != nil {
					return err
				}
			}
		}

		events, err := app.FindCollectionByNameOrId("events")
		if err != nil {
			return err
		}
		for _, name := range []string{"ap_id", "edit_token", "parent_event"} {
			events.Fields.RemoveByName(name)
		}
		return app.Save(events)
	}, func(app core.App) error {
		events, err := app.FindCollectionByNameOrId("events")
		if err != nil {
			return err
		}
		for _, name := range []string{"ap_id", "edit_token"} {
			if events.Fields.GetByName(name) == nil {
				events.Fields.Add(&core.TextField{Name: name})
			}
		}
		if events.Fields.GetByName("parent_event") == nil {
			events.Fields.Add(&core.RelationField{Name: "parent_event", CollectionId: events.Id, MaxSelect: 1})
		}
		return app.Save(events)
	})
}
