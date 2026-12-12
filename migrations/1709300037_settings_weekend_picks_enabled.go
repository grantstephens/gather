package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// Feature switches are all "enabled" flags. hide_weekend_picks (1709300035)
// was the odd one out, so replace it with weekend_picks_enabled. Existing
// settings keep their current behaviour: picks stay on unless they were hidden.
func init() {
	m.Register(func(app core.App) error {
		settings, err := app.FindCollectionByNameOrId("settings")
		if err != nil {
			return err
		}
		if settings.Fields.GetByName("weekend_picks_enabled") == nil {
			settings.Fields.Add(&core.BoolField{Name: "weekend_picks_enabled"})
			if err := app.Save(settings); err != nil {
				return err
			}
		}
		hasOld := settings.Fields.GetByName("hide_weekend_picks") != nil

		records, err := app.FindAllRecords("settings")
		if err != nil {
			return err
		}
		for _, rec := range records {
			rec.Set("weekend_picks_enabled", !hasOld || !rec.GetBool("hide_weekend_picks"))
			if err := app.SaveNoValidate(rec); err != nil {
				return err
			}
		}

		if hasOld {
			settings.Fields.RemoveByName("hide_weekend_picks")
			return app.Save(settings)
		}
		return nil
	}, func(app core.App) error {
		settings, err := app.FindCollectionByNameOrId("settings")
		if err != nil {
			return err
		}
		if settings.Fields.GetByName("hide_weekend_picks") == nil {
			settings.Fields.Add(&core.BoolField{Name: "hide_weekend_picks"})
			if err := app.Save(settings); err != nil {
				return err
			}
		}
		records, err := app.FindAllRecords("settings")
		if err != nil {
			return err
		}
		for _, rec := range records {
			rec.Set("hide_weekend_picks", !rec.GetBool("weekend_picks_enabled"))
			if err := app.SaveNoValidate(rec); err != nil {
				return err
			}
		}
		settings.Fields.RemoveByName("weekend_picks_enabled")
		return app.Save(settings)
	})
}
