package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// Submitters' addresses are deleted once an event is moderated; this clears the
// ones kept by events moderated before that.
func init() {
	m.Register(func(app core.App) error {
		_, err := app.DB().NewQuery("UPDATE events SET author_email = '' WHERE status IN ('published', 'cancelled') AND author_email != ''").Execute()
		return err
	}, nil)
}
