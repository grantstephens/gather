package migrations

import (
	"github.com/grantstephens/gather/internal/textutil"

	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// 1709300025 stopped after the events, so places and tags still hold HTML
// entities. Decoding is idempotent.
func init() {
	m.Register(func(app core.App) error {
		return textutil.DecodeAllExisting(app)
	}, func(app core.App) error {
		return nil // decoding is not reversible, and not worth reversing
	})
}
