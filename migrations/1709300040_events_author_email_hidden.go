package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// author_email is the address an anonymous submitter leaves for moderation
// replies. Hidden, it is left out of API responses and can't be filtered or
// sorted on; hooks.RegisterPrivacyHooks shows it to admins and editors.
func init() {
	m.Register(func(app core.App) error {
		return setAuthorEmailHidden(app, true)
	}, func(app core.App) error {
		return setAuthorEmailHidden(app, false)
	})
}

func setAuthorEmailHidden(app core.App, hidden bool) error {
	events, err := app.FindCollectionByNameOrId("events")
	if err != nil {
		return err
	}
	field := events.Fields.GetByName("author_email")
	if field == nil || field.GetHidden() == hidden {
		return nil
	}
	field.SetHidden(hidden)
	return app.Save(events)
}
