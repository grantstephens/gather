package activitypub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

// The relay actor (relay@host, type Application) exists because Mobilizon only lists
// remote events that were Announced by an actor it follows. Mobilizon admins follow
// this actor; every event we publish is then Announced through it.

const publicAudience = "https://www.w3.org/ns/activitystreams#Public"

// announceDelay lets the Create land before the Announce that references it.
const announceDelay = 10 * time.Second

func relayID(baseURL string) string { return baseURL + "/ap/relay" }

func RelayActorJSON(app core.App, baseURL string) ([]byte, error) {
	settings, err := app.FindFirstRecordByFilter("settings", "id != ''")
	if err != nil {
		return nil, err
	}
	id := relayID(baseURL)
	actor := map[string]any{
		"@context":          []string{"https://www.w3.org/ns/activitystreams", "https://w3id.org/security/v1"},
		"type":              "Application",
		"id":                id,
		"preferredUsername": "relay",
		"name":              "Gather relay",
		"url":               baseURL,
		"inbox":             id + "/inbox",
		"outbox":            id + "/outbox",
		"followers":         id + "/followers",
		"publicKey": map[string]any{
			"id":           id + "#main-key",
			"owner":        id,
			"publicKeyPem": settings.GetString("ap_public_key"),
		},
	}
	return json.MarshalIndent(actor, "", "  ")
}

// HandleRelayInbox takes the Follows and Undos of the relay actor.
func HandleRelayInbox(app core.App, baseURL string, r *http.Request) error {
	return receive(app, baseURL, r, localInbox{
		actorID:  relayID(baseURL),
		table:    "ap_relay_followers",
		acceptID: relayID(baseURL) + "/accept",
	})
}

// RelayCollection serves the relay actor's "followers" or "outbox" collection,
// which give a count at most.
func RelayCollection(app core.App, baseURL, which string) ([]byte, error) {
	total := 0
	if which == "followers" {
		n, err := app.CountRecords("ap_relay_followers")
		if err != nil {
			return nil, err
		}
		total = int(n)
	}
	return json.Marshal(OrderedCollection{
		Context:    "https://www.w3.org/ns/activitystreams",
		Type:       "OrderedCollection",
		ID:         relayID(baseURL) + "/" + which,
		TotalItems: total,
	})
}

// QueueRelayEvent sends an event lifecycle activity ("Create", "Update" or "Delete") to every
// relay follower. Create/Update carry the Event, authored by the instance actor, which owns it.
// Create is followed by an Announce from the relay actor, which is what makes Mobilizon list it.
// Delete carries just the event id; Mobilizon re-fetches it and sees the 410.
func QueueRelayEvent(app core.App, baseURL string, event *core.Record, activityType string) error {
	followers, err := app.FindRecordsByFilter("ap_relay_followers", "id != ''", "", 0, 0)
	if err != nil {
		return err
	}
	inboxes := map[string]bool{}
	for _, f := range followers {
		inbox := f.GetString("shared_inbox_url")
		if inbox == "" {
			inbox = f.GetString("inbox_url")
		}
		inboxes[inbox] = true
	}
	targets := make([]eventTarget, 0, len(inboxes))
	for inbox := range inboxes {
		targets = append(targets, eventTarget{inbox: inbox, announcer: relayID(baseURL)})
	}
	return queueEventTargets(app, baseURL, event, activityType, targets)
}

// eventTarget is one inbox to send an event to, and the actor that Announces it there.
type eventTarget struct {
	inbox     string
	announcer string
}

// queueEventTargets queues the owner's activity (Create/Update/Delete from the instance actor)
// to each target inbox, plus, for Create, an Announce from the target's announcer actor.
func queueEventTargets(app core.App, baseURL string, event *core.Record, activityType string, targets []eventTarget) error {
	if len(targets) == 0 {
		return nil
	}

	eventID := fmt.Sprintf("%s/ap/events/%s", baseURL, event.Id)
	var object any = eventID
	if activityType != "Delete" {
		ev, err := eventToAPEvent(app, event, baseURL)
		if err != nil {
			return err
		}
		object = ev
	}
	now := time.Now()
	activity := Activity{
		Context: "https://www.w3.org/ns/activitystreams",
		Type:    activityType,
		ID:      fmt.Sprintf("%s/ap/activities/%s/%d", baseURL, event.Id, now.UnixNano()),
		Actor:   baseURL + "/ap/actor",
		To:      []string{publicAudience},
		Object:  object,
	}

	for _, t := range targets {
		if err := queueDeliveryAt(app, activity, t.inbox, now); err != nil {
			return err
		}
		if activityType == "Create" {
			announce := Activity{
				Context: "https://www.w3.org/ns/activitystreams",
				Type:    "Announce",
				ID:      fmt.Sprintf("%s/announce/%d", t.announcer, now.UnixNano()),
				Actor:   t.announcer,
				To:      []string{publicAudience},
				Cc:      []string{t.announcer + "/followers"},
				Object:  eventID,
			}
			if err := queueDeliveryAt(app, announce, t.inbox, now.Add(announceDelay)); err != nil {
				return err
			}
		}
	}
	return nil
}
