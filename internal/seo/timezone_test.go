package seo

import (
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/testutil"
	"github.com/grantstephens/gather/internal/tz"
)

// Server-rendered times are in the site's zone, whatever zone the process is in.
func TestPagesUseTheSiteZone(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	auckland, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	tz.Set(app, auckland)

	add := func(collection string, fields map[string]any) *core.Record {
		col, err := app.FindCollectionByNameOrId(collection)
		if err != nil {
			t.Fatal(err)
		}
		r := core.NewRecord(col)
		r.Load(fields)
		if err := app.Save(r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	// 19:30 on the 2nd in Auckland is the morning of the 2nd in UTC
	start := time.Date(2027, 6, 2, 19, 30, 0, 0, auckland)
	place := add("places", map[string]any{"name": "Hall", "slug": "hall", "status": "approved"})
	event := add("events", map[string]any{
		"title": "Quiz", "status": "published", "start_datetime": start.UTC(), "place": place.Id,
	})

	page, err := BuildEventPage(app, event, "https://example.com", start.Add(-48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Wednesday 2 June 2027, 7:30 PM"; page.DateText != want {
		t.Errorf("event page: got %q, want %q", page.DateText, want)
	}
	if want := `"startDate": "2027-06-02T19:30:00+12:00"`; !strings.Contains(page.JSONLD, want) {
		t.Errorf("JSON-LD: missing %s in %s", want, page.JSONLD)
	}
	html, err := GeneratePlaceHTML(app, place.Id, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Wednesday 2 June, 7:30 PM NZST"; !strings.Contains(string(html), want) {
		t.Errorf("place page: missing %q in %s", want, html)
	}
	home, err := GenerateHomeHTML(app, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Wednesday, 2 June 2027"; !strings.Contains(string(home), want) {
		t.Errorf("home page: missing %q in %s", want, home)
	}
	if got, want := formatEventDate("2027-06-02 07:30:00.000Z", auckland), "Wed, Jun 2 · 7:30 PM"; got != want {
		t.Errorf("home shell: got %q, want %q", got, want)
	}
}
