package hooks_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"

	"github.com/grantstephens/gather/internal/hooks"
	"github.com/grantstephens/gather/internal/testutil"
)

type site struct {
	t   *testing.T
	app *tests.TestApp
	mux http.Handler
}

func newSite(t *testing.T) *site {
	t.Helper()
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Cleanup)
	hooks.RegisterModerationHooks(app)
	router, err := apis.NewRouter(app)
	if err != nil {
		t.Fatal(err)
	}
	mux, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	return &site{t, app, mux}
}

func (s *site) add(collection string, fields map[string]any) *core.Record {
	s.t.Helper()
	col, err := s.app.FindCollectionByNameOrId(collection)
	if err != nil {
		s.t.Fatal(err)
	}
	r := core.NewRecord(col)
	r.Load(fields)
	if col.IsAuth() {
		r.SetPassword("password12345")
	}
	if err := s.app.Save(r); err != nil {
		s.t.Fatal(err)
	}
	return r
}

func (s *site) event(status string, fields map[string]any) *core.Record {
	s.t.Helper()
	all := map[string]any{"title": "An event", "status": status, "start_datetime": "2027-03-01 19:00:00.000Z"}
	for k, v := range fields {
		all[k] = v
	}
	return s.add("events", all)
}

// user returns a new account's id and token
func (s *site) user(role string) (string, string) {
	s.t.Helper()
	r := s.add("users", map[string]any{"email": role + "@example.test", "role": role})
	token, err := r.NewStaticAuthToken(0)
	if err != nil {
		s.t.Fatal(err)
	}
	return r.Id, token
}

func (s *site) do(method, url, token, body string) (int, string) {
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", token)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func (s *site) get(collection, id, field string) string {
	s.t.Helper()
	r, err := s.app.FindRecordById(collection, id)
	if err != nil {
		s.t.Fatal(err)
	}
	return r.GetString(field)
}

func TestOnlyTheAuthorSeesAndEditsAnUnpublishedEvent(t *testing.T) {
	s := newSite(t)
	authorID, author := s.user("user")
	other := s.add("users", map[string]any{"email": "other@example.test", "role": "user"})
	otherToken, err := other.NewStaticAuthToken(0)
	if err != nil {
		t.Fatal(err)
	}
	orphan := s.event("pending", nil)
	mine := s.event("pending", map[string]any{"author": authorID})

	const records = "/api/collections/events/records/"
	for _, c := range []struct {
		name, method, id, token string
		want                    int
	}{
		{"guest editing an event without an author", "PATCH", orphan.Id, "", 404},
		{"author viewing", "GET", mine.Id, author, 200},
		{"author editing", "PATCH", mine.Id, author, 200},
		{"another member viewing", "GET", mine.Id, otherToken, 404},
		{"guest viewing an event without an author", "GET", orphan.Id, "", 404},
	} {
		if code, body := s.do(c.method, records+c.id, c.token, `{"title":"Changed"}`); code != c.want {
			t.Errorf("%s: %d, want %d: %s", c.name, code, c.want, body)
		}
	}
	if _, body := s.do("GET", strings.TrimSuffix(records, "/"), author, ""); !strings.Contains(body, mine.Id) || strings.Contains(body, orphan.Id) {
		t.Errorf("author's list: %s", body)
	}
}

func TestHiddenPicksAreStaffOnly(t *testing.T) {
	s := newSite(t)
	_, editor := s.user("editor")
	hidden := s.add("picks", map[string]any{"title": "Secret", "slug": "secret", "hidden": true})
	for token, want := range map[string]bool{"": false, editor: true} {
		if _, body := s.do("GET", "/api/collections/picks/records", token, ""); strings.Contains(body, hidden.Id) != want {
			t.Errorf("staff = %v: %s", want, body)
		}
		if code, _ := s.do("GET", "/api/collections/picks/records/"+hidden.Id, token, ""); (code == 200) != want {
			t.Errorf("staff = %v: view gave %d", want, code)
		}
	}
}

func TestOnlyPublishingApprovesPlaceAndTags(t *testing.T) {
	for _, role := range []string{"admin", "editor"} {
		t.Run(role, func(t *testing.T) {
			s := newSite(t)
			_, token := s.user(role)
			place := s.add("places", map[string]any{"name": "Hall", "status": "pending", "location": map[string]any{"lon": 1, "lat": 1}, "latitude": 1, "longitude": 1})
			tag := s.add("tags", map[string]any{"name": "music", "status": "pending"})
			event := s.event("pending", map[string]any{"place": place.Id, "tags": []string{tag.Id}})
			url := "/api/collections/events/records/" + event.Id

			for _, body := range []string{`{"title":"Edited"}`, `{"status":"cancelled"}`} {
				if code, out := s.do("PATCH", url, token, body); code != 200 {
					t.Fatalf("%d %s", code, out)
				}
				if p, tg := s.get("places", place.Id, "status"), s.get("tags", tag.Id, "status"); p != "pending" || tg != "pending" {
					t.Errorf("after %s: place %s, tag %s", body, p, tg)
				}
			}
			if code, out := s.do("PATCH", url, token, `{"status":"published"}`); code != 200 {
				t.Fatalf("%d %s", code, out)
			}
			if p, tg := s.get("places", place.Id, "status"), s.get("tags", tag.Id, "status"); p != "approved" || tg != "approved" {
				t.Errorf("after publishing: place %s, tag %s", p, tg)
			}
		})
	}
}

func TestCreatingAPendingPlaceOrTagAgainReturnsIt(t *testing.T) {
	s := newSite(t)
	_, member := s.user("user")
	place := s.add("places", map[string]any{"name": "Hall", "status": "pending", "osm_id": 42, "osm_type": "node", "latitude": 1, "longitude": 1})
	tag := s.add("tags", map[string]any{"name": "music", "status": "pending"})

	for collection, c := range map[string]struct{ body, id string }{
		"places": {`{"name":"The Hall","osm_id":42,"osm_type":"node","latitude":1,"longitude":1}`, place.Id},
		"tags":   {`{"name":"music"}`, tag.Id},
	} {
		for _, token := range []string{"", member} {
			code, body := s.do("POST", "/api/collections/"+collection+"/records", token, c.body)
			var got struct{ ID string }
			if err := json.Unmarshal([]byte(body), &got); err != nil || code != 200 || got.ID != c.id {
				t.Errorf("%s: %d %s", collection, code, body)
			}
		}
	}
}

func TestPublishedAtRecordsTheFirstPublication(t *testing.T) {
	s := newSite(t)
	event := s.event("pending", nil)
	if got := s.get("events", event.Id, "published_at"); got != "" {
		t.Fatalf("pending event has published_at %q", got)
	}
	event.Set("status", "published")
	if err := s.app.Save(event); err != nil {
		t.Fatal(err)
	}
	first := s.get("events", event.Id, "published_at")
	if first == "" {
		t.Fatal("publishing did not set published_at")
	}
	if _, body := s.do("GET", "/api/collections/events/records/"+event.Id, "", ""); strings.Contains(body, "published_at") {
		t.Errorf("published_at is public: %s", body)
	}
	event.Set("status", "cancelled")
	if err := s.app.Save(event); err != nil {
		t.Fatal(err)
	}
	if got := s.get("events", event.Id, "published_at"); got != first {
		t.Errorf("published_at = %q, want %q", got, first)
	}
}

func TestMigrationsBackfillExistingEvents(t *testing.T) {
	s := newSite(t)
	const email = "who@example.test"
	published := s.event("published", map[string]any{"author_email": email})
	posted := s.event("cancelled", map[string]any{"author_email": email, "ap_posted_at": "2026-01-02 03:04:05.000Z"})
	rejected := s.event("cancelled", nil)
	pending := s.event("pending", map[string]any{"author_email": email})
	if _, err := s.app.DB().NewQuery("UPDATE events SET published_at = ''").Execute(); err != nil {
		t.Fatal(err)
	}

	for _, m := range core.AppMigrations.Items() {
		if m.File == "1709300041_events_published_at.go" || m.File == "1709300043_forget_moderated_author_emails.go" {
			if err := m.Up(s.app); err != nil {
				t.Fatal(err)
			}
		}
	}

	if got, want := s.get("events", published.Id, "published_at"), s.get("events", published.Id, "created"); got != want {
		t.Errorf("published: published_at = %q, want %q", got, want)
	}
	if got := s.get("events", posted.Id, "published_at"); got != "2026-01-02 03:04:05.000Z" {
		t.Errorf("cancelled after posting: published_at = %q", got)
	}
	if got := s.get("events", rejected.Id, "published_at"); got != "" {
		t.Errorf("rejected: published_at = %q", got)
	}
	for id, want := range map[string]string{published.Id: "", posted.Id: "", pending.Id: email} {
		if got := s.get("events", id, "author_email"); got != want {
			t.Errorf("%s: author_email = %q, want %q", s.get("events", id, "status"), got, want)
		}
	}
}
