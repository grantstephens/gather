package hooks

import (
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"

	"github.com/grantstephens/gather/internal/background"
)

// hashColor returns a deterministic HSL color string derived from the tag name.
func hashColor(name string) string {
	h := fnv.New32a()
	h.Write([]byte(name))
	hue := h.Sum32() % 360
	return fmt.Sprintf("hsl(%d, 65%%, 45%%)", hue)
}

// settingFlag reads a boolean from the settings record. A missing record (a
// fresh install) gives def.
func settingFlag(app core.App, field string, def bool) bool {
	rec, err := app.FindFirstRecordByFilter("settings", "id != ''")
	if err != nil {
		return def
	}
	return rec.GetBool(field)
}

// isStaff reports whether the request comes from a superuser, admin or editor.
func isStaff(e *core.RecordRequestEvent) bool {
	if e.HasSuperuserAuth() {
		return true
	}
	return e.Auth != nil && staffRole(e.Auth)
}

// staffRole reports whether a signed-in user is an admin or editor.
func staffRole(auth *core.Record) bool {
	role := auth.GetString("role")
	return role == "admin" || role == "editor"
}

// pendingDuplicate returns the pending place or tag that a create of record
// would collide with, or nil.
func pendingDuplicate(app core.App, record *core.Record) *core.Record {
	filter := "status = 'pending' && name = {:name}"
	params := dbx.Params{"name": record.GetString("name")}
	if record.Collection().Name == "places" {
		osmID, osmType := record.GetInt("osm_id"), record.GetString("osm_type")
		if osmID == 0 || osmType == "" {
			return nil
		}
		filter = "status = 'pending' && osm_id = {:id} && osm_type = {:type}"
		params = dbx.Params{"id": osmID, "type": osmType}
	}
	existing, err := app.FindFirstRecordByFilter(record.Collection(), filter, params)
	if err != nil {
		return nil
	}
	return existing
}

// reusePending answers a guest's or member's create with the matching pending
// row: they can't look it up, and creating it again would fail as not unique.
func reusePending(e *core.RecordRequestEvent) error {
	if !isStaff(e) {
		if existing := pendingDuplicate(e.App, e.Record); existing != nil {
			if err := apis.EnrichRecord(e.RequestEvent, existing); err != nil {
				return err
			}
			return e.JSON(http.StatusOK, existing)
		}
	}
	return e.Next()
}

// markPublished records the first time an event is saved as published
func markPublished(e *core.RecordEvent) error {
	if e.Record.GetString("status") == "published" && e.Record.GetDateTime("published_at").IsZero() {
		e.Record.Set("published_at", types.NowDateTime())
	}
	return e.Next()
}

func RegisterModerationHooks(app core.App) {
	app.OnRecordCreate("events").BindFunc(markPublished)
	app.OnRecordUpdate("events").BindFunc(markPublished)
	app.OnRecordCreateRequest("places", "tags").BindFunc(reusePending)

	// Backfill colors for any existing tags that have none (non-blocking)
	app.OnServe().BindFunc(func(e *core.ServeEvent) error {
		background.Go(e.App, func() {
			tags, err := e.App.FindAllRecords("tags")
			if err == nil {
				for _, tag := range tags {
					if tag.GetString("color") == "" {
						tag.Set("color", hashColor(tag.GetString("name")))
						_ = e.App.Save(tag)
					}
				}
			}
		})
		return e.Next()
	})

	// Auto-assign color to tags on create if not provided
	app.OnRecordCreateRequest("tags").BindFunc(func(e *core.RecordRequestEvent) error {
		if e.Record.GetString("color") == "" {
			e.Record.Set("color", hashColor(e.Record.GetString("name")))
		}
		return e.Next()
	})

	// Auto-set status on places create
	app.OnRecordCreateRequest("places").BindFunc(func(e *core.RecordRequestEvent) error {
		if e.HasSuperuserAuth() {
			// Superusers can set any status, default to approved
			if e.Record.GetString("status") == "" {
				e.Record.Set("status", "approved")
			}
			return e.Next()
		}
		// Non-superusers always get pending status
		e.Record.Set("status", "pending")
		return e.Next()
	})

	// Auto-set status on tags create
	app.OnRecordCreateRequest("tags").BindFunc(func(e *core.RecordRequestEvent) error {
		if e.HasSuperuserAuth() {
			// Superusers can set any status, default to approved
			if e.Record.GetString("status") == "" {
				e.Record.Set("status", "approved")
			}
			return e.Next()
		}
		// Non-superusers always get pending status
		e.Record.Set("status", "pending")
		return e.Next()
	})

	// Publishing an event approves the pending place and tags it uses
	approveEventDeps := func(e *core.RecordRequestEvent) {
		if e.Record.GetString("status") != "published" {
			return
		}
		if placeId := e.Record.GetString("place"); placeId != "" {
			if place, err := app.FindRecordById("places", placeId); err == nil && place.GetString("status") == "pending" {
				place.Set("status", "approved")
				_ = app.Save(place)
			}
		}
		for _, tagId := range e.Record.GetStringSlice("tags") {
			if tag, err := app.FindRecordById("tags", tagId); err == nil && tag.GetString("status") == "pending" {
				tag.Set("status", "approved")
				_ = app.Save(tag)
			}
		}
	}

	app.OnRecordCreateRequest("events").BindFunc(func(e *core.RecordRequestEvent) error {
		staff := isStaff(e)
		if !staff {
			// The author is whoever is signed in, and the slug is generated: a
			// chosen one could shadow another event's URL.
			author := ""
			if e.Auth != nil {
				author = e.Auth.Id
			}
			e.Record.Set("author", author)
			e.Record.Set("slug", "")
		}

		if !staff && e.Auth == nil && !settingFlag(app, "anonymous_submissions_enabled", true) {
			return e.ForbiddenError("Anonymous submissions are turned off. Log in to submit an event.", nil)
		}

		// With moderation off, everyone else's submissions go live, and the
		// places and tags they bring are approved with them.
		moderated := settingFlag(app, "moderation_enabled", true)

		if !staff {
			status := e.Record.GetString("status")
			switch {
			case !moderated && status != "draft" && status != "cancelled":
				e.Record.Set("status", "published")
			case status == "published" || status == "cancelled":
				// Regular users can only create as draft or pending
				e.Record.Set("status", "pending")
			}
		}
		if staff || !moderated {
			approveEventDeps(e)
		}
		return e.Next()
	})

	app.OnRecordUpdateRequest("events").BindFunc(func(e *core.RecordRequestEvent) error {
		if isStaff(e) {
			approveEventDeps(e)
		}
		// Regular users cannot publish or cancel, reassign an event or move its URL.
		if !isStaff(e) {
			status := e.Record.GetString("status")
			if status == "published" || status == "cancelled" {
				return errors.New("you do not have permission to set this event status")
			}
			for _, f := range []string{"author", "slug"} {
				e.Record.Set(f, e.Record.Original().GetString(f))
			}
		}
		return e.Next()
	})

	// Cascade blocking: prevent event publish if place or tags are pending
	app.OnRecordUpdateRequest("events").BindFunc(func(e *core.RecordRequestEvent) error {
		newStatus := e.Record.GetString("status")

		// Only check when publishing
		if newStatus != "published" {
			return e.Next()
		}

		// Staff can bypass cascade checks
		if isStaff(e) {
			return e.Next()
		}

		// Check place status
		placeId := e.Record.GetString("place")
		if placeId != "" {
			place, err := app.FindRecordById("places", placeId)
			if err != nil {
				return errors.New("failed to verify place status")
			}
			if place.GetString("status") != "approved" {
				return errors.New("cannot publish event: the associated place is still pending approval")
			}
		}

		// Check tags status
		tagIds := e.Record.GetStringSlice("tags")
		for _, tagId := range tagIds {
			tag, err := app.FindRecordById("tags", tagId)
			if err != nil {
				return errors.New("failed to verify tag status")
			}
			if tag.GetString("status") != "approved" {
				return errors.New("cannot publish event: one or more tags are still pending approval")
			}
		}

		return e.Next()
	})
}
