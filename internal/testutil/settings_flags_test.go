package testutil

import (
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/core"
)

// The enabled-flags migration keeps every value when it runs down and up again.
func TestSettingsEnabledFlagsMigrationRoundTrip(t *testing.T) {
	app, err := NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()

	col, err := app.FindCollectionByNameOrId("settings")
	if err != nil {
		t.Fatal(err)
	}
	rec := core.NewRecord(col)
	rec.Set("anonymous_submissions_enabled", true)
	rec.Set("moderation_enabled", true)
	rec.Set("full_height_images_enabled", true)
	rec.Set("weekend_picks_enabled", false)
	rec.Set("week_start", "saturday")
	if err := app.Save(rec); err != nil {
		t.Fatal(err)
	}

	var mig *core.Migration
	for _, item := range core.AppMigrations.Items() {
		if strings.Contains(item.File, "settings_enabled_flags") {
			mig = item
		}
	}
	if mig == nil {
		t.Fatal("migration not registered")
	}

	if err := mig.Down(app); err != nil {
		t.Fatalf("down: %v", err)
	}
	old, err := app.FindFirstRecordByFilter("settings", "")
	if err != nil {
		t.Fatal(err)
	}
	if !old.GetBool("allow_anonymous") || !old.GetBool("require_moderation") || !old.GetBool("show_full_height_event_images") {
		t.Error("renamed flags lost their values going down")
	}
	if !old.GetBool("hide_weekend_picks") || old.GetBool("monday_as_start_of_week") {
		t.Error("hide/monday not derived correctly going down")
	}

	old.Set("monday_as_start_of_week", true)
	if err := app.Save(old); err != nil {
		t.Fatal(err)
	}

	if err := mig.Up(app); err != nil {
		t.Fatalf("up: %v", err)
	}
	got, err := app.FindFirstRecordByFilter("settings", "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.GetBool("anonymous_submissions_enabled") || !got.GetBool("moderation_enabled") || !got.GetBool("full_height_images_enabled") {
		t.Error("renamed flags lost their values going up")
	}
	if got.GetBool("weekend_picks_enabled") {
		t.Error("picks were hidden before, so must stay off")
	}
	if got.GetString("week_start") != "monday" {
		t.Errorf("week_start = %q, want monday", got.GetString("week_start"))
	}
}
