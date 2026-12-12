package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// anonymous_submissions_enabled and moderation_enabled used to do nothing:
// the site always took anonymous submissions and always held them for review,
// whatever the checkboxes said. They are enforced now, so switch both on for
// existing instances to keep the site behaving as it did. Admins can then turn
// them off on purpose.
func init() {
	m.Register(func(app core.App) error {
		records, err := app.FindAllRecords("settings")
		if err != nil {
			return err
		}
		for _, rec := range records {
			rec.Set("anonymous_submissions_enabled", true)
			rec.Set("moderation_enabled", true)
			if err := app.SaveNoValidate(rec); err != nil {
				return err
			}
		}
		return nil
	}, nil)
}
