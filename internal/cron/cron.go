package cron

import (
	"time"

	"github.com/grantstephens/gather/internal/activitypub"
	"github.com/grantstephens/gather/internal/background"
	"github.com/grantstephens/gather/internal/tz"
	dbx "github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// Register registers all housekeeping cron jobs on the app.
func Register(app core.App, baseURL string) {
	addJob := func(id, spec string, fn func()) {
		if err := app.Cron().Add(id, spec, background.Tracked(app, fn)); err != nil {
			app.Logger().Error("cron: failed to register job", "job", id, "error", err)
		}
	}

	// Clean up exhausted AP delivery queue records older than 7 days
	addJob("ap-queue-cleanup", "0 3 * * *", func() {
		cutoff := time.Now().AddDate(0, 0, -7)
		records, err := app.FindRecordsByFilter(
			"ap_delivery_queue",
			"attempts >= 5 && created < {:cutoff}",
			"-created", 500, 0,
			dbx.Params{"cutoff": cutoff.UTC().Format("2006-01-02 15:04:05")},
		)
		if err != nil {
			app.Logger().Error("ap-queue-cleanup: query error", "error", err)
			return
		}
		for _, r := range records {
			if err := app.Delete(r); err != nil {
				app.Logger().Error("ap-queue-cleanup: delete error", "id", r.Id, "error", err)
			}
		}
		app.Logger().Info("ap-queue-cleanup: pruned exhausted records", "count", len(records))
	})

	// Post events to Fediverse followers N days before they happen (settings.ap_event_lead_days).
	// Posting is stamped on the event, so a tick can never post one twice.
	addJob("ap-event-schedule", "*/15 * * * *", func() {
		if baseURL == "" || !activitypub.Enabled(app) {
			return
		}
		if _, err := activitypub.PostDueEvents(app, baseURL, time.Now(), tz.Of(app)); err != nil {
			app.Logger().Error("ap-event-schedule: failed", "error", err)
		}
	})

	// Announce this weekend's picks Mon-Wed; ap_announced flag prevents double-posting
	addJob("picks-ap-announcement", "0 9 * * 1-3", func() {
		if baseURL == "" {
			return
		}
		if !activitypub.Enabled(app) {
			return
		}

		now := time.Now().In(tz.Of(app))
		// Upcoming Saturday (days until Saturday from Mon=5, Tue=4)
		daysUntilSat := (6 - int(now.Weekday()) + 7) % 7
		saturday := now.AddDate(0, 0, daysUntilSat)
		sunday := saturday.AddDate(0, 0, 1)

		satStr := saturday.Format("2006-01-02")
		sunStr := sunday.Format("2006-01-02 23:59:59")

		picks, err := app.FindRecordsByFilter(
			"picks",
			"hidden = false && ap_announced = false && start_date >= {:sat} && start_date <= {:sun}",
			"start_date", 10, 0,
			dbx.Params{"sat": satStr, "sun": sunStr},
		)
		if err != nil {
			app.Logger().Error("picks-ap-announcement: query error", "error", err)
			return
		}

		for _, p := range picks {
			activity := activitypub.CreateActivityForPicks(p, baseURL)
			if err := activitypub.QueueDeliveryToFollowers(app, activity); err != nil {
				app.Logger().Error("picks-ap-announcement: queue error", "picks_id", p.Id, "error", err)
				continue
			}
			p.Set("ap_announced", true)
			if err := app.Save(p); err != nil {
				app.Logger().Error("picks-ap-announcement: save error", "picks_id", p.Id, "error", err)
			}
		}
		if len(picks) > 0 {
			app.Logger().Info("picks-ap-announcement: announced picks", "count", len(picks))
		}
	})

	// Cancel events stuck in pending for more than 90 days (if moderation_enabled is enabled)
	addJob("stale-pending-cleanup", "0 4 * * *", func() {
		settings, err := app.FindFirstRecordByFilter("settings", "id != ''")
		if err != nil || !settings.GetBool("moderation_enabled") {
			return
		}
		cutoff := time.Now().AddDate(0, 0, -90)
		records, err := app.FindRecordsByFilter(
			"events",
			"status = 'pending' && created < {:cutoff}",
			"-created", 500, 0,
			dbx.Params{"cutoff": cutoff.UTC().Format("2006-01-02 15:04:05")},
		)
		if err != nil {
			app.Logger().Error("stale-pending-cleanup: query error", "error", err)
			return
		}
		for _, r := range records {
			r.Set("status", "cancelled")
			if err := app.Save(r); err != nil {
				app.Logger().Error("stale-pending-cleanup: save error", "event_id", r.Id, "error", err)
			}
		}
		if len(records) > 0 {
			app.Logger().Info("stale-pending-cleanup: cancelled stale pending events", "count", len(records))
		}
	})
}
