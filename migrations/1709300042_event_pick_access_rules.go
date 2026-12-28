package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
	"github.com/pocketbase/pocketbase/tools/types"
)

// An event without an author matched a guest's empty id, so anyone could edit
// it while unpublished. Authors could not see their own unpublished events, and
// hidden picks were public.
func init() {
	const (
		staff     = "@request.auth.role = 'admin' || @request.auth.role = 'editor'"
		published = "status = 'published' || " + staff
	)

	setRules := func(app core.App, eventRead, eventUpdate, pickRead string) error {
		events, err := app.FindCollectionByNameOrId("events")
		if err != nil {
			return err
		}
		events.ListRule = types.Pointer(eventRead)
		events.ViewRule = types.Pointer(eventRead)
		events.UpdateRule = types.Pointer(eventUpdate)
		if err := app.Save(events); err != nil {
			return err
		}
		picks, err := app.FindCollectionByNameOrId("picks")
		if err != nil {
			return err
		}
		picks.ListRule = types.Pointer(pickRead)
		picks.ViewRule = types.Pointer(pickRead)
		return app.Save(picks)
	}

	m.Register(func(app core.App) error {
		return setRules(app,
			published+" || (@request.auth.id != '' && author = @request.auth.id)",
			staff+" || (@request.auth.id != '' && @request.auth.id = author && status != 'published')",
			"hidden = false || "+staff)
	}, func(app core.App) error {
		return setRules(app, published, staff+" || (@request.auth.id = author && status != 'published')", "")
	})
}
