package seo

import (
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/testutil"
)

// A series that began in the past but still has dates to come is upcoming: its
// place and tag keep their pages, and every listing shows its next date.
func TestRunningSeriesCountsAsUpcoming(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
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
	now := time.Now().UTC()
	// Started three weeks ago; the next date is in two days.
	start := now.Add(48*time.Hour).AddDate(0, 0, -21)
	next := start.AddDate(0, 0, 21)

	series := func(name, rule string) (place, tag, event *core.Record) {
		place = add("places", map[string]any{"name": name, "slug": name + "-hall", "status": "approved"})
		tag = add("tags", map[string]any{"name": name + "-tag", "status": "approved"})
		event = add("events", map[string]any{
			"title": name + " quiz", "slug": name + "-quiz", "status": "published",
			"start_datetime": start, "recurrence_rule": rule, "place": place.Id, "tags": []string{tag.Id},
		})
		return place, tag, event
	}
	place, tag, event := series("running", "FREQ=WEEKLY")
	over, _, _ := series("over", "FREQ=WEEKLY;COUNT=2")

	raw, err := GenerateSitemap(app, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	xml := string(raw)
	for _, want := range []string{"/place/running-hall<", "/tag/running-tag<"} {
		if !strings.Contains(xml, want) {
			t.Errorf("sitemap: missing %s", want)
		}
	}
	for _, unwanted := range []string{"/place/over-hall<", "/tag/over-tag<"} {
		if strings.Contains(xml, unwanted) {
			t.Errorf("sitemap: listed %s", unwanted)
		}
	}

	wantDate := next.Local().Format("Monday 2 January")
	for what, render := range map[string]func() ([]byte, error){
		"place page": func() ([]byte, error) { return GeneratePlaceHTML(app, place.Id, "https://example.com") },
		"tag page":   func() ([]byte, error) { return GenerateTagHTML(app, tag.GetString("name"), "https://example.com") },
	} {
		page, err := render()
		if err != nil {
			t.Errorf("%s: %v", what, err)
		} else if !strings.Contains(string(page), "running quiz") || !strings.Contains(string(page), wantDate) {
			t.Errorf("%s: want the series on %s:\n%s", what, wantDate, page)
		}
	}
	if _, err := GeneratePlaceHTML(app, over.Id, "https://example.com"); err == nil {
		t.Error("a finished series should not give its place a page")
	}

	home, err := GenerateHomeHTML(app, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(home), "running quiz") || strings.Contains(string(home), "over quiz") {
		t.Errorf("home: want only the running series:\n%s", home)
	}

	page, err := BuildEventPage(app, event, "https://example.com", now)
	if err != nil {
		t.Fatal(err)
	}
	if page.Venue == nil || page.Venue.URL == "" || len(page.Tags) != 1 {
		t.Errorf("event page: venue and tag should link: %+v %+v", page.Venue, page.Tags)
	}
	// the page crawlers index shows the next date, not the first one
	wantLong := longDateTime(next, time.Local)
	if page.DateText != wantLong || !strings.Contains(page.JSONLD, `"startDate": "`+next.Truncate(time.Millisecond).Local().Format(time.RFC3339)) {
		t.Errorf("event page: want %q, got %q and %s", wantLong, page.DateText, page.JSONLD)
	}
	if got := event.GetDateTime("start_datetime").Time(); !got.Equal(start) {
		t.Errorf("building the page moved the stored start to %v", got)
	}
}
