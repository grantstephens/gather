package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// Every feature switch in the admin settings is an "enabled" flag, and the
// week start is a choice of day. This renames the older flags in place (their
// values are kept) and replaces the two that were shaped differently:
//
//	hide_weekend_picks      -> weekend_picks_enabled (inverted)
//	monday_as_start_of_week -> week_start (sunday..saturday)
var settingsRenames = [][2]string{
	{"allow_anonymous", "anonymous_submissions_enabled"},
	{"require_moderation", "moderation_enabled"},
	{"show_full_height_event_images", "full_height_images_enabled"},
}

var weekDays = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

func rename(settings *core.Collection, from, to string) {
	if f := settings.Fields.GetByName(from); f != nil && settings.Fields.GetByName(to) == nil {
		f.SetName(to)
	}
}

func init() {
	m.Register(func(app core.App) error {
		settings, err := app.FindCollectionByNameOrId("settings")
		if err != nil {
			return err
		}
		for _, r := range settingsRenames {
			rename(settings, r[0], r[1])
		}
		if settings.Fields.GetByName("weekend_picks_enabled") == nil {
			settings.Fields.Add(&core.BoolField{Name: "weekend_picks_enabled"})
		}
		if settings.Fields.GetByName("week_start") == nil {
			// Empty means Sunday.
			settings.Fields.Add(&core.SelectField{Name: "week_start", Values: weekDays, MaxSelect: 1})
		}
		if err := app.Save(settings); err != nil {
			return err
		}

		hasHide := settings.Fields.GetByName("hide_weekend_picks") != nil
		hasMonday := settings.Fields.GetByName("monday_as_start_of_week") != nil
		records, err := app.FindAllRecords("settings")
		if err != nil {
			return err
		}
		for _, rec := range records {
			// Picks stay on unless the old flag hid them.
			rec.Set("weekend_picks_enabled", !hasHide || !rec.GetBool("hide_weekend_picks"))
			if hasMonday && rec.GetBool("monday_as_start_of_week") {
				rec.Set("week_start", "monday")
			}
			if err := app.SaveNoValidate(rec); err != nil {
				return err
			}
		}

		settings.Fields.RemoveByName("hide_weekend_picks")
		settings.Fields.RemoveByName("monday_as_start_of_week")
		return app.Save(settings)
	}, func(app core.App) error {
		settings, err := app.FindCollectionByNameOrId("settings")
		if err != nil {
			return err
		}
		for _, r := range settingsRenames {
			rename(settings, r[1], r[0])
		}
		if settings.Fields.GetByName("hide_weekend_picks") == nil {
			settings.Fields.Add(&core.BoolField{Name: "hide_weekend_picks"})
		}
		if settings.Fields.GetByName("monday_as_start_of_week") == nil {
			settings.Fields.Add(&core.BoolField{Name: "monday_as_start_of_week"})
		}
		if err := app.Save(settings); err != nil {
			return err
		}

		records, err := app.FindAllRecords("settings")
		if err != nil {
			return err
		}
		for _, rec := range records {
			rec.Set("hide_weekend_picks", !rec.GetBool("weekend_picks_enabled"))
			rec.Set("monday_as_start_of_week", rec.GetString("week_start") == "monday")
			if err := app.SaveNoValidate(rec); err != nil {
				return err
			}
		}
		settings.Fields.RemoveByName("weekend_picks_enabled")
		settings.Fields.RemoveByName("week_start")
		return app.Save(settings)
	})
}
