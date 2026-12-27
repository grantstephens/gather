package hooks

import "github.com/pocketbase/pocketbase/core"

// authorEmail is the address an anonymous submitter leaves for moderation
// replies. It is a hidden field (migration 1709300040), so PocketBase leaves it
// out of responses, realtime messages and expands, and refuses it in filters
// and sorts, for everyone but superusers.
const authorEmail = "author_email"

// RegisterPrivacyHooks lets admins and editors read a submitter's address and
// keeps it out of everyone else's responses.
func RegisterPrivacyHooks(app core.App) {
	// PocketBase drops hidden fields from what non-superusers send, so take the
	// address from the body again.
	app.OnRecordCreateRequest("events").BindFunc(func(e *core.RecordRequestEvent) error {
		var body struct {
			Email string `json:"author_email" form:"author_email"`
		}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("Failed to read the submitted event.", err)
		}
		if body.Email != "" {
			e.Record.Set(authorEmail, body.Email)
		}
		return e.Next()
	})

	// Hide is explicit as well, so the address stays private even if the field
	// is unhidden in the dashboard.
	app.OnRecordEnrich("events").BindFunc(func(e *core.RecordEnrichEvent) error {
		if auth := e.RequestInfo.Auth; auth != nil && (auth.IsSuperuser() || staffRole(auth)) {
			e.Record.Unhide(authorEmail)
		} else {
			e.Record.Hide(authorEmail)
		}
		return e.Next()
	})
}
