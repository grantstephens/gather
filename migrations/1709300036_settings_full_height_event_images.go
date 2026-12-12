package migrations

import (
	"slices"

	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// fullHeightImageThumbs are width-only thumbs (height follows the image's
// aspect ratio) used by the event page when show_full_height_event_images
// is on. PocketBase only generates thumbs listed on the field.
var fullHeightImageThumbs = []string{"400x0", "800x0"}

func init() {
	m.Register(func(app core.App) error {
		settings, err := app.FindCollectionByNameOrId("settings")
		if err != nil {
			return err
		}
		if settings.Fields.GetByName("show_full_height_event_images") == nil {
			settings.Fields.Add(&core.BoolField{Name: "show_full_height_event_images"})
			if err := app.Save(settings); err != nil {
				return err
			}
		}

		events, err := app.FindCollectionByNameOrId("events")
		if err != nil {
			return err
		}
		if events.Fields.GetByName("image_display") == nil {
			// Empty means "use the site default".
			events.Fields.Add(&core.SelectField{Name: "image_display", Values: []string{"cropped", "full"}, MaxSelect: 1})
		}
		field, ok := events.Fields.GetByName("image").(*core.FileField)
		if !ok {
			return app.Save(events)
		}
		for _, t := range fullHeightImageThumbs {
			if !slices.Contains(field.Thumbs, t) {
				field.Thumbs = append(field.Thumbs, t)
			}
		}
		return app.Save(events)
	}, func(app core.App) error {
		settings, err := app.FindCollectionByNameOrId("settings")
		if err != nil {
			return err
		}
		if settings.Fields.GetByName("show_full_height_event_images") != nil {
			settings.Fields.RemoveByName("show_full_height_event_images")
			if err := app.Save(settings); err != nil {
				return err
			}
		}

		events, err := app.FindCollectionByNameOrId("events")
		if err != nil {
			return err
		}
		events.Fields.RemoveByName("image_display")
		field, ok := events.Fields.GetByName("image").(*core.FileField)
		if !ok {
			return app.Save(events)
		}
		kept := slices.DeleteFunc(slices.Clone(field.Thumbs), func(t string) bool {
			return slices.Contains(fullHeightImageThumbs, t)
		})
		field.Thumbs = kept
		return app.Save(events)
	})
}
