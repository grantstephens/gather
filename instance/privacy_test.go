package instance_test

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/subscriptions"

	"github.com/grantstephens/gather/instance"
	"github.com/grantstephens/gather/internal/background"
)

const submitter = "shy.submitter@example.test"

func do(site *instance.Instance, method, path, token, contentType string, body io.Reader) (int, string) {
	r := httptest.NewRequest(method, path, body)
	r.Header.Set("User-Agent", "Googlebot/2.1") // so /event/ pages are rendered
	if token != "" {
		r.Header.Set("Authorization", token)
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	site.Handler.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func token(t *testing.T, user *core.Record) string {
	t.Helper()
	tok, err := user.NewStaticAuthToken(0)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// subscribe registers a realtime client for event changes, signed in as auth
// (nil for a visitor).
func subscribe(site *instance.Instance, auth *core.Record) subscriptions.Client {
	c := subscriptions.NewDefaultClient()
	c.Subscribe("events")
	if auth != nil {
		c.Set(apis.RealtimeClientAuthKey, auth)
	}
	site.App.SubscriptionsBroker().Register(c)
	return c
}

func nextMessage(t *testing.T, c subscriptions.Client) string {
	t.Helper()
	select {
	case m := <-c.Channel():
		return string(m.Data)
	case <-time.After(5 * time.Second):
		t.Fatal("no realtime message")
		return ""
	}
}

// The address is deleted once the submitter has been told the outcome, or at
// once when there is no outcome to tell. It is kept if the email did not go.
func TestSubmitterEmailIsDeletedAfterModeration(t *testing.T) {
	for _, c := range []struct {
		name      string
		moderated bool
		outcome   string // status the editor sets, "" for none
		mailFails bool
		want      string
	}{
		{"approved", true, "published", false, ""},
		{"rejected", true, "cancelled", false, ""},
		{"approval email fails", true, "published", true, ""},
		{"still pending", true, "", false, submitter},
		{"unmoderated submission", false, "", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			site := open(t, "Europe/London", "https://example.test")
			app := site.App
			app.OnMailerSend().BindFunc(func(*core.MailerEvent) error {
				if c.mailFails {
					return errors.New("mail server is down")
				}
				return nil // never send
			})
			settings, err := app.FindFirstRecordByFilter("settings", "id != ''")
			if err != nil {
				t.Fatal(err)
			}
			settings.Set("moderation_enabled", c.moderated)
			if err := app.Save(settings); err != nil {
				t.Fatal(err)
			}
			editor := save(t, app, "users", map[string]any{"email": "editor@example.test", "role": "editor"})

			code, body := do(site, http.MethodPost, "/api/collections/events/records", "", "application/json",
				strings.NewReader(`{"title":"Quiz","status":"pending","start_datetime":"2099-01-06 19:00:00.000Z","author_email":"`+submitter+`"}`))
			if code != http.StatusOK {
				t.Fatalf("submit: %d %s", code, body)
			}
			event, err := app.FindFirstRecordByData("events", "title", "Quiz")
			if err != nil {
				t.Fatal(err)
			}
			if c.outcome != "" {
				code, body = do(site, http.MethodPatch, "/api/collections/events/records/"+event.Id, token(t, editor), "application/json",
					strings.NewReader(`{"status":"`+c.outcome+`"}`))
				if code != http.StatusOK {
					t.Fatalf("moderate: %d %s", code, body)
				}
			}
			background.Wait(app)

			event, err = app.FindRecordById("events", event.Id)
			if err != nil {
				t.Fatal(err)
			}
			if got := event.GetString("author_email"); got != c.want {
				t.Errorf("stored author_email %q, want %q", got, c.want)
			}
		})
	}
}

// An anonymous submitter's address reaches moderators and the approval email,
// and nobody else: not visitors, not other members, through no API, feed or
// federation endpoint.
func TestSubmitterEmailOnlyReachesStaff(t *testing.T) {
	site := open(t, "Europe/London", "https://example.test")
	app := site.App

	var mu sync.Mutex
	var mailedTo []string
	app.OnMailerSend().BindFunc(func(e *core.MailerEvent) error {
		mu.Lock()
		defer mu.Unlock()
		for _, a := range e.Message.To {
			mailedTo = append(mailedTo, a.Address)
		}
		return nil // never send
	})

	editor := save(t, app, "users", map[string]any{"email": "editor@example.test", "role": "editor"})
	member := save(t, app, "users", map[string]any{"email": "member@example.test", "role": "user"})

	// The submit page posts a multipart form.
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	soon := time.Now().AddDate(0, 1, 0) // the listing only reaches two years ahead
	for k, v := range map[string]string{
		"title": "Coffee morning", "status": "pending",
		"start_datetime": soon.Format("2006-01-02") + " 10:00:00.000Z", "author_email": submitter,
	} {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	code, body := do(site, http.MethodPost, "/api/collections/events/records", "", w.FormDataContentType(), &form)
	if code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, body)
	}
	if strings.Contains(body, submitter) {
		t.Errorf("submit response: %s", body)
	}
	event, err := app.FindFirstRecordByData("events", "title", "Coffee morning")
	if err != nil {
		t.Fatal(err)
	}
	if got := event.GetString("author_email"); got != submitter {
		t.Fatalf("stored author_email %q", got)
	}

	// Other clients post JSON.
	code, body = do(site, http.MethodPost, "/api/collections/events/records", "", "application/json",
		strings.NewReader(`{"title":"Quiz","status":"pending","start_datetime":"2099-01-06 19:00:00.000Z","author_email":"quiz@example.test"}`))
	if code != http.StatusOK || strings.Contains(body, "quiz@example.test") {
		t.Errorf("submit JSON: %d %s", code, body)
	}
	if quiz, err := app.FindFirstRecordByData("events", "title", "Quiz"); err != nil || quiz.GetString("author_email") != "quiz@example.test" {
		t.Fatalf("JSON submission did not keep its address: %v", err)
	}

	// Moderators see who sent a pending event.
	code, body = do(site, http.MethodGet, "/api/collections/events/records?filter=status='pending'", token(t, editor), "", nil)
	if code != http.StatusOK || !strings.Contains(body, submitter) {
		t.Errorf("editor's pending list: %d %s", code, body)
	}

	visitor := subscribe(site, nil)
	staff := subscribe(site, editor)

	// An editor publishes it from the moderation queue.
	code, body = do(site, http.MethodPatch, "/api/collections/events/records/"+event.Id, token(t, editor), "application/json",
		strings.NewReader(`{"status":"published"}`))
	if code != http.StatusOK || strings.Contains(body, submitter) {
		t.Fatalf("publish: %d %s", code, body)
	}
	if msg := nextMessage(t, visitor); !strings.Contains(msg, "Coffee morning") || strings.Contains(msg, submitter) {
		t.Errorf("visitor's realtime message: %s", msg)
	}
	if msg := nextMessage(t, staff); strings.Contains(msg, submitter) {
		t.Errorf("editor's realtime message after the address was deleted: %s", msg)
	}
	background.Wait(app)
	mu.Lock()
	if !strings.Contains(strings.Join(mailedTo, " "), submitter) {
		t.Errorf("approval email went to %v", mailedTo)
	}
	mu.Unlock()

	save(t, app, "picks", map[string]any{"title": "Weekend", "slug": "weekend", "events": []string{event.Id}})

	event, err = app.FindRecordById("events", event.Id)
	if err != nil {
		t.Fatal(err)
	}
	// Events moderated before addresses were deleted still hold one, so a
	// published event with an address must not leak it either.
	event.Set("author_email", submitter)
	if err := app.Save(event); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, want string }{
		{"/api/collections/events/records", "Coffee morning"},
		{"/api/collections/events/records/" + event.Id, "Coffee morning"},
		{"/api/collections/picks/records?expand=events", "Coffee morning"},
		{"/api/events/expanded?start=" + soon.Format("2006-01-02") + "&end=" + soon.Format("2006-01-02"), "Coffee morning"},
		{"/api/events/expanded/" + event.Id, "Coffee morning"},
		{"/api/events/upcoming?event=" + event.Id, "Coffee morning"},
		{"/api/search?q=coffee", "Coffee morning"},
		{"/feed.rss", "Coffee morning"},
		{"/feed.ics", "Coffee morning"},
		{"/ics/event/" + event.Id, "Coffee morning"},
		{"/ap/events/" + event.Id, "Coffee morning"},
		{"/ap/outbox?page=1", "Coffee morning"},
		{"/event/" + event.GetString("slug"), "Coffee morning"},
		{"/sitemap.xml", event.GetString("slug")},
	} {
		for who, tok := range map[string]string{"visitor": "", "member": token(t, member)} {
			code, body := do(site, http.MethodGet, c.path, tok, "", nil)
			if code != http.StatusOK || !strings.Contains(body, c.want) || strings.Contains(body, submitter) {
				t.Errorf("%s %s: %d %s", who, c.path, code, body)
			}
		}
	}
	code, body = do(site, http.MethodGet, "/api/collections/events/records/"+event.Id, token(t, editor), "", nil)
	if code != http.StatusOK || !strings.Contains(body, submitter) {
		t.Errorf("editor's view: %d %s", code, body)
	}

	// Nor can anyone else find the address by searching for it.
	for _, q := range []string{"filter=author_email~'shy'", "sort=author_email"} {
		code, body := do(site, http.MethodGet, "/api/collections/events/records?"+q, "", "", nil)
		if code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", q, code, body)
		}
	}
}
