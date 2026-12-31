package hooks

import (
	"time"

	"github.com/grantstephens/gather/internal/background"
	"github.com/grantstephens/gather/internal/tz"

	"github.com/grantstephens/gather/internal/activitypub"

	"github.com/pocketbase/pocketbase/core"
)

// queueRelay sends the event in the Event shape to relay followers (Mobilizon) and to
// followers of the event's place and town actors. old is the event as they last got it, nil
// if this is the first they hear of it or it hasn't moved.
func queueRelay(app core.App, baseURL string, event, old *core.Record, activityType string) {
	if !activitypub.Enabled(app) {
		return
	}
	background.Go(app, func() {
		if err := activitypub.QueueRelayEvent(app, baseURL, event, activityType); err != nil {
			app.Logger().Error("ap-relay: failed to queue "+activityType, "event_id", event.Id, "error", err)
		}
		if err := activitypub.QueueSubjectEvent(app, baseURL, event, old, activityType); err != nil {
			app.Logger().Error("ap-subject: failed to queue "+activityType, "event_id", event.Id, "error", err)
		}
	})
}

// The Fediverse post for an event goes out a few days before it (see
// activitypub.PublishEvent), not when it is published, so these three helpers
// only talk to followers when that is actually due or when followers already
// have the post. The relay (Mobilizon) is separate and stays immediate.

// publishToFollowers posts the event now if its post time has arrived.
func publishToFollowers(app core.App, baseURL string, ev *core.Record) {
	if !activitypub.Enabled(app) {
		return
	}
	background.Go(app, func() {
		if _, err := activitypub.PublishEvent(app, baseURL, ev, time.Now(), tz.Of(app)); err != nil {
			app.Logger().Error("ap: failed to queue Create activity", "event_id", ev.Id, "error", err)
		}
	})
}

// updateFollowers sends an Update when followers have the post, and otherwise
// lets the edit ride along with the not-yet-sent Create.
func updateFollowers(app core.App, baseURL string, ev *core.Record) {
	if !activitypub.Enabled(app) {
		return
	}
	background.Go(app, func() {
		postedAt := activitypub.PostedAt(app, ev.Id)
		if postedAt.IsZero() {
			if _, err := activitypub.PublishEvent(app, baseURL, ev, time.Now(), tz.Of(app)); err != nil {
				app.Logger().Error("ap: failed to queue Create activity", "event_id", ev.Id, "error", err)
			}
			return
		}
		posted := ev.Clone()
		posted.Set("ap_posted_at", postedAt)
		if err := activitypub.QueueDeliveryToFollowers(app, activitypub.CreateActivityForEvent(posted, baseURL, "Update", tz.Of(app))); err != nil {
			app.Logger().Error("ap: failed to queue Update activity", "event_id", ev.Id, "error", err)
		}
	})
}

// deleteFromFollowers sends a Delete only if followers have the post.
func deleteFromFollowers(app core.App, baseURL string, ev *core.Record, clearMarker bool) {
	if !activitypub.Enabled(app) {
		return
	}
	background.Go(app, func() {
		if activitypub.PostedAt(app, ev.Id).IsZero() && ev.GetDateTime("ap_posted_at").IsZero() {
			return
		}
		if err := activitypub.QueueDeliveryToFollowers(app, activitypub.CreateActivityForEvent(ev, baseURL, "Delete", tz.Of(app))); err != nil {
			app.Logger().Error("ap: failed to queue Delete activity", "event_id", ev.Id, "error", err)
		}
		if clearMarker {
			if err := activitypub.ClearPosted(app, ev.Id); err != nil {
				app.Logger().Error("ap: failed to clear posted marker", "event_id", ev.Id, "error", err)
			}
		}
	})
}

func RegisterEventHooks(app core.App, baseURL string) {
	alerts := &alertLimit{}
	app.OnRecordAfterCreateSuccess("events").BindFunc(func(e *core.RecordEvent) error {
		sendModeratorAlert(app, *e.Record, baseURL, alerts)
		// Published or cancelled without moderation: there is no outcome to send.
		if status := e.Record.GetString("status"); status == "published" || status == "cancelled" {
			forgetSubmitterEmail(e.App, e.Record)
		}
		if e.Record.GetString("status") == "published" {
			publishToFollowers(app, baseURL, e.Record)
			queueRelay(app, baseURL, e.Record, nil, "Create")
		}
		return e.Next()
	})

	app.OnRecordAfterUpdateSuccess("events").BindFunc(func(e *core.RecordEvent) error {
		old := e.Record.Original()
		oldStatus := old.GetString("status")
		newStatus := e.Record.GetString("status")

		// Leaving the queue or drafts for good is the moderation outcome. The
		// submitter's address is deleted whether or not they could be told: a
		// failed mail is not retried. Only an anonymous submitter waits on a draft.
		if (oldStatus == "pending" || oldStatus == "draft") && (newStatus == "published" || newStatus == "cancelled") {
			if oldStatus == "pending" || e.Record.GetString("author_email") != "" {
				if newStatus == "published" {
					sendApprovalNotification(app, *e.Record, baseURL)
				} else {
					sendRejectionNotification(app, *e.Record, baseURL)
				}
			}
			forgetSubmitterEmail(e.App, e.Record)
		}

		// a cancelled event that had been published is still on Mobilizon
		onRelay := oldStatus == "cancelled" && !old.GetDateTime("published_at").IsZero()

		switch {
		case oldStatus != "published" && newStatus == "published":
			publishToFollowers(app, baseURL, e.Record)
			if onRelay {
				queueRelay(app, baseURL, e.Record, old, "Update")
			} else {
				queueRelay(app, baseURL, e.Record, nil, "Create")
			}
		case oldStatus == "published" && newStatus == "published":
			updateFollowers(app, baseURL, e.Record)
			queueRelay(app, baseURL, e.Record, old, "Update")
		case oldStatus == "published":
			deleteFromFollowers(app, baseURL, e.Record, true)
			if newStatus == "cancelled" {
				queueRelay(app, baseURL, e.Record, old, "Update")
			} else {
				queueRelay(app, baseURL, e.Record, old, "Delete")
			}
		case oldStatus == "cancelled" && newStatus != "cancelled":
			// cancelled events stay visible on Mobilizon until deleted
			queueRelay(app, baseURL, e.Record, old, "Delete")
		case onRelay && old.GetString("place") != e.Record.GetString("place"):
			queueRelay(app, baseURL, e.Record, old, "Update")
		}

		return e.Next()
	})

	app.OnRecordAfterDeleteSuccess("events").BindFunc(func(e *core.RecordEvent) error {
		if e.Record.GetString("status") == "published" {
			deleteFromFollowers(app, baseURL, e.Record, false)
			queueRelay(app, baseURL, e.Record, nil, "Delete")
		} else if e.Record.GetString("status") == "cancelled" {
			queueRelay(app, baseURL, e.Record, nil, "Delete")
		}
		return e.Next()
	})
}
