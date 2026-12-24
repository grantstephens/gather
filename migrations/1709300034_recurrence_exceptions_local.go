package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"

	"github.com/grantstephens/gather/internal/recurrence"
)

// Recurring events are now expanded in the server's local timezone, so
// occurrence dates (and the exceptions that cancel them) are local dates.
// Exceptions saved before were UTC dates; convert them in place. A no-op on a
// UTC server.
func init() {
	m.Register(func(app core.App) error {
		records, err := app.FindRecordsByFilter("events", "recurrence_rule != '' && recurrence_exceptions != ''", "", 0, 0)
		if err != nil {
			return err
		}
		for _, rec := range records {
			old := rec.GetString("recurrence_exceptions")
			converted := recurrence.ExceptionsToLocal(rec.GetDateTime("start_datetime").Time(), old)
			if converted == old {
				continue
			}
			rec.Set("recurrence_exceptions", converted)
			if err := app.Save(rec); err != nil {
				return err
			}
		}
		return nil
	}, nil)
}
