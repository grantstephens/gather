package instance_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/instance"
	"github.com/grantstephens/gather/internal/background"
)

// Closing a site lets its background work finish with the database first.
func TestCloseWaitsForBackgroundWork(t *testing.T) {
	site, err := instance.Open(t.TempDir(), instance.Config{Location: time.UTC, Frontend: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	var queried atomic.Bool
	background.Go(site.App, func() {
		<-release
		_, err := site.App.FindAllRecords("events")
		queried.Store(err == nil)
	})
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	if err := site.Close(); err != nil {
		t.Fatal(err)
	}
	if !queried.Load() {
		t.Error("Close returned before the background work had used the database")
	}
}

func TestOpenNeedsLocation(t *testing.T) {
	if _, err := instance.Open(t.TempDir(), instance.Config{Frontend: fstest.MapFS{}}); err == nil {
		t.Fatal("Open accepted a Config without a Location")
	}
}

func open(t *testing.T, zone, baseURL string) *instance.Instance {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	site, err := instance.Open(t.TempDir(), instance.Config{
		BaseURL:  baseURL,
		Location: loc,
		Frontend: fstest.MapFS{"index.html": {Data: []byte("<title>Gather</title>")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := site.Close(); err != nil {
			t.Error(err)
		}
	})
	return site
}

func get(site *instance.Instance, path string, header ...string) (int, string) {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	site.Handler.ServeHTTP(w, r)
	body, _ := io.ReadAll(w.Body)
	return w.Code, string(body)
}

func save(t *testing.T, app core.App, collection string, fields map[string]any) *core.Record {
	t.Helper()
	col, err := app.FindCollectionByNameOrId(collection)
	if err != nil {
		t.Fatal(err)
	}
	r := core.NewRecord(col)
	r.Load(fields)
	if col.IsAuth() {
		r.SetPassword("password12345")
	}
	if err := app.Save(r); err != nil {
		t.Fatal(err)
	}
	return r
}

// Sites open in one process keep their own events, zone and logins.
func TestSitesInOneProcessAreSeparate(t *testing.T) {
	london := open(t, "Europe/London", "https://london.example.test")
	auckland := open(t, "Pacific/Auckland", "https://auckland.example.test")

	// Tuesday 19:00 in London is Wednesday 08:00 in Auckland.
	for site, title := range map[*instance.Instance]string{london: "Ceilidh", auckland: "Hangi"} {
		save(t, site.App, "events", map[string]any{
			"title": title, "status": "published",
			"start_datetime": "2027-01-05 19:00:00.000Z", "recurrence_rule": "FREQ=WEEKLY;COUNT=3",
		})
	}
	for _, c := range []struct {
		site               *instance.Instance
		mine, theirs, tzid string
	}{
		{london, "Ceilidh", "Hangi", "TZID=Europe/London:20270105T190000"},
		{auckland, "Hangi", "Ceilidh", "TZID=Pacific/Auckland:20270106T080000"},
	} {
		code, feed := get(c.site, "/feed.ics")
		if code != http.StatusOK || !strings.Contains(feed, c.mine) || strings.Contains(feed, c.theirs) || !strings.Contains(feed, c.tzid) {
			t.Errorf("%s feed: %d %s", c.mine, code, feed)
		}
	}

	// Same id and email on both, so only the signing secret differs.
	var token string
	for _, site := range []*instance.Instance{london, auckland} {
		admin := save(t, site.App, "users", map[string]any{
			"id": "sameuserid00001", "email": "admin@example.test", "role": "admin",
		})
		if site == london {
			var err error
			if token, err = admin.NewAuthToken(); err != nil {
				t.Fatal(err)
			}
		}
	}
	for site, want := range map[*instance.Instance]int{london: http.StatusOK, auckland: http.StatusUnauthorized} {
		if code, body := get(site, "/api/newsletter/admin", "Authorization", token); code != want {
			t.Errorf("admin route: got %d, want %d: %s", code, want, body)
		}
	}

	if code, body := get(london, "/_/"); strings.Contains(body, "PocketBase") {
		t.Errorf("dashboard is served: %d %s", code, body)
	}
}
