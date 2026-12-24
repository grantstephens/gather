package hooks

import (
	"errors"
	"fmt"
	"hash/fnv"

	"github.com/pocketbase/pocketbase/core"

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

func RegisterModerationHooks(app core.App) {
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

	// Auto-approve place and tags when an admin/editor creates or updates an event
	approveEventDeps := func(e *core.RecordRequestEvent, force bool) {
		isPrivileged := e.HasSuperuserAuth() || (e.Auth != nil && e.Auth.GetString("role") == "admin")
		if !isPrivileged && !force {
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
		isStaff := e.HasSuperuserAuth()
		if e.Auth != nil {
			role := e.Auth.GetString("role")
			isStaff = isStaff || role == "admin" || role == "editor"
		}

		if !isStaff && e.Auth == nil && !settingFlag(app, "anonymous_submissions_enabled", true) {
			return e.ForbiddenError("Anonymous submissions are turned off. Log in to submit an event.", nil)
		}

		// With moderation off, everyone else's submissions go live, and the
		// places and tags they bring are approved with them.
		moderated := settingFlag(app, "moderation_enabled", true)
		approveEventDeps(e, !isStaff && !moderated)

		if !isStaff {
			status := e.Record.GetString("status")
			switch {
			case !moderated && status != "draft" && status != "cancelled":
				e.Record.Set("status", "published")
			case status == "published" || status == "cancelled":
				// Regular users can only create as draft or pending
				e.Record.Set("status", "pending")
			}
		}
		return e.Next()
	})

	app.OnRecordUpdateRequest("events").BindFunc(func(e *core.RecordRequestEvent) error {
		approveEventDeps(e, false)
		// Enforce status on update: regular users cannot set status to published or cancelled
		if !e.HasSuperuserAuth() {
			role := ""
			if e.Auth != nil {
				role = e.Auth.GetString("role")
			}
			if role != "admin" && role != "editor" {
				status := e.Record.GetString("status")
				if status == "published" || status == "cancelled" {
					return errors.New("you do not have permission to set this event status")
				}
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

		// Superusers and admin/editor role users can bypass cascade checks
		if e.HasSuperuserAuth() {
			return e.Next()
		}
		if e.Auth != nil {
			role := e.Auth.GetString("role")
			if role == "admin" || role == "editor" {
				return e.Next()
			}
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
