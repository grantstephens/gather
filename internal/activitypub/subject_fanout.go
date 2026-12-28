package activitypub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/grantstephens/gather/internal/slug"

	"github.com/pocketbase/pocketbase/core"
)

// QueueSubjectEvent sends an event lifecycle activity ("Create", "Update" or "Delete") to
// followers of the event's place and town actors. Each group owns its own copy of the event
// (attributedTo the group, id under the group), and sends the activity itself, which is
// what Mobilizon needs to show it in a follower's group feed. An inbox that follows both
// gets one copy, from the first subject (place before town) it follows.
//
// old is the event as followers last got it, if they did. An Update after a move
// deletes the copy from the subjects the event left and creates it for those it
// joined.
func QueueSubjectEvent(app core.App, baseURL string, event, old *core.Record, activityType string) error {
	var was, is map[string]*Subject
	var order []string // inboxes, in the order first seen
	var err error
	if old != nil {
		if was, err = subjectInboxes(app, old, &order); err != nil {
			return err
		}
	}
	if activityType != "Delete" || old == nil {
		if is, err = subjectInboxes(app, event, &order); err != nil {
			return err
		}
	}

	now := time.Now()
	activities := map[string]Activity{}
	queue := func(inbox, typ string, s *Subject) error {
		activity, ok := activities[typ+s.Key()]
		if !ok {
			groupID := subjectActorID(baseURL, s.Kind, s.Ref)
			var object any = groupID + "/events/" + event.Id
			if typ != "Delete" {
				ev, err := eventToAPEventAs(app, event, baseURL, s)
				if err != nil {
					return err
				}
				object = ev
			}
			activity = Activity{
				Context: "https://www.w3.org/ns/activitystreams",
				Type:    typ,
				ID:      fmt.Sprintf("%s/activities/%s/%d", groupID, event.Id, now.UnixNano()),
				Actor:   baseURL + "/ap/actor",
				To:      []string{publicAudience},
				Cc:      []string{groupID + "/followers"},
				Object:  object,
			}
			activities[typ+s.Key()] = activity
		}
		return queueDeliveryAt(app, activity, inbox, now)
	}

	for _, inbox := range order {
		from, to := was[inbox], is[inbox]
		switch {
		case activityType == "Delete":
			if from == nil {
				from = to
			}
			err = queue(inbox, "Delete", from)
		case activityType == "Update" && from != nil && to != nil && from.Key() == to.Key():
			err = queue(inbox, "Update", to)
		default:
			if from != nil {
				err = queue(inbox, "Delete", from)
			}
			if err == nil && to != nil {
				err = queue(inbox, "Create", to)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// subjectInboxes maps each inbox following one of the event's subjects to the
// subject it gets the event from, appending inboxes not yet in order.
func subjectInboxes(app core.App, event *core.Record, order *[]string) (map[string]*Subject, error) {
	inboxes := map[string]*Subject{}
	for _, s := range eventSubjects(app, event) {
		followers, err := app.FindRecordsByFilter("ap_subject_followers", "subject = {:s}", "", 0, 0, map[string]any{"s": s.Key()})
		if err != nil {
			return nil, err
		}
		for _, f := range followers {
			inbox := f.GetString("shared_inbox_url")
			if inbox == "" {
				inbox = f.GetString("inbox_url")
			}
			if inboxes[inbox] == nil {
				inboxes[inbox] = s
				if !slices.Contains(*order, inbox) {
					*order = append(*order, inbox)
				}
			}
		}
	}
	return inboxes, nil
}

// SubjectEventObject serves a group's copy of an event: 200 with the Event while the event is
// visible and belongs to the subject, otherwise 410 with a Tombstone.
func SubjectEventObject(app core.App, baseURL, kind, ref, eventID string) ([]byte, int) {
	objectID := subjectActorID(baseURL, kind, ref) + "/events/" + eventID
	if event, err := app.FindRecordById("events", eventID); err == nil {
		if visible(event) {
			for _, s := range eventSubjects(app, event) {
				if s.Kind == kind && s.Ref == ref {
					ap, err := eventToAPEventAs(app, event, baseURL, s)
					if err == nil {
						if body, err := json.Marshal(ap); err == nil {
							return body, http.StatusOK
						}
					}
					return []byte(`{"error":"failed to render event"}`), http.StatusInternalServerError
				}
			}
		}
	}
	body, _ := json.Marshal(map[string]string{
		"@context":   "https://www.w3.org/ns/activitystreams",
		"type":       "Tombstone",
		"id":         objectID,
		"formerType": "Event",
	})
	return body, http.StatusGone
}

// eventSubjects returns the place and town actors an event belongs to, if its place is approved.
func eventSubjects(app core.App, event *core.Record) []*Subject {
	placeID := event.GetString("place")
	if placeID == "" {
		return nil
	}
	place, err := FindSubject(app, "place", placeID)
	if err != nil {
		return nil
	}
	subjects := []*Subject{place}
	if rec, err := app.FindRecordById("places", placeID); err == nil {
		if town, err := FindSubject(app, "town", slug.Slugify(rec.GetString("city"))); err == nil {
			subjects = append(subjects, town)
		}
	}
	return subjects
}
