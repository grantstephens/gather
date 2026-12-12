package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("settings")
		if err != nil {
			return err
		}
		if collection.Fields.GetByName("hide_weekend_picks") != nil {
			return nil
		}
		collection.Fields.Add(&core.BoolField{Name: "hide_weekend_picks"}) // defaults to false
		return app.Save(collection)
	}, func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("settings")
		if err != nil {
			return err
		}
		if collection.Fields.GetByName("hide_weekend_picks") == nil {
			return nil
		}
		collection.Fields.RemoveByName("hide_weekend_picks")
		return app.Save(collection)
	})
}
