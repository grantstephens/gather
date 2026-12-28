package recurrence_test

import (
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/recurrence"
	"github.com/grantstephens/gather/internal/testutil"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Cleanup()
	os.Exit(code)
}

func addRecord(t testing.TB, app core.App, collection string, fields map[string]any) string {
	t.Helper()
	col, err := app.FindCollectionByNameOrId(collection)
	if err != nil {
		t.Fatal(err)
	}
	r := core.NewRecord(col)
	r.Load(fields)
	if err := app.Save(r); err != nil {
		t.Fatalf("save %s: %v", collection, err)
	}
	return r.Id
}

func TestListExpandedEventsPages(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	defer func(prev *time.Location) { time.Local = prev }(time.Local)
	time.Local = time.UTC

	place := addRecord(t, app, "places", map[string]any{"name": "Hall", "city": "Perth", "status": "approved"})
	tag := addRecord(t, app, "tags", map[string]any{"name": "music", "status": "approved"})
	event := func(title, start, rule, exceptions string) {
		addRecord(t, app, "events", map[string]any{
			"title": title, "description": title, "status": "published",
			"start_datetime": start, "recurrence_rule": rule, "recurrence_exceptions": exceptions,
			"place": place, "tags": []string{tag},
		})
	}
	event("late", "2027-03-20 10:00:00.000Z", "", "")
	event("weekly", "2027-03-01 10:00:00.000Z", "FREQ=WEEKLY;COUNT=4", "2027-03-15")
	event("early", "2027-03-02 10:00:00.000Z", "", "")
	event("outside", "2027-05-01 10:00:00.000Z", "", "")

	from := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	want := []string{"weekly 03-01", "early 03-02", "weekly 03-08", "late 03-20", "weekly 03-22"}
	var got []string
	for page := 1; page <= 4; page++ {
		events, total, err := recurrence.ListExpandedEvents(app, from, from.AddDate(0, 1, 0), "Perth", []string{tag}, page, 2)
		if err != nil {
			t.Fatal(err)
		}
		if total != len(want) {
			t.Fatalf("page %d: total = %d, want %d", page, total, len(want))
		}
		if events == nil {
			t.Fatalf("page %d: nil events would serialise as null", page)
		}
		for _, e := range events {
			got = append(got, e.Title+" "+e.StartDatetime[5:10])
			expand, _ := e.Expand.(map[string]any)
			if expand["place"] == nil || expand["tags"] == nil {
				t.Errorf("%s: relations not expanded: %v", e.Title, e.Expand)
			}
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// (page-1)*pageSize must not overflow into a negative offset
	const huge = math.MaxInt / 2
	for name, list := range map[string]func() ([]recurrence.ExpandedEvent, int, error){
		"range": func() ([]recurrence.ExpandedEvent, int, error) {
			return recurrence.ListExpandedEvents(app, from, from.AddDate(0, 1, 0), "", nil, huge, 3)
		},
		"upcoming": func() ([]recurrence.ExpandedEvent, int, error) {
			return recurrence.ListUpcomingExpanded(app, from, "", nil, huge, 3)
		},
	} {
		if events, _, err := list(); err != nil || len(events) != 0 {
			t.Errorf("%s, huge page: %d events, %v", name, len(events), err)
		}
	}
}

func TestListExpandedEventsEmpty(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()

	events, total, err := recurrence.ListExpandedEvents(app, time.Now(), time.Now().AddDate(0, 3, 0), "", nil, 1, 20)
	if err != nil || total != 0 || events == nil || len(events) != 0 {
		t.Errorf("got %#v, %d, %v", events, total, err)
	}
}

func BenchmarkListExpandedEvents(b *testing.B) {
	app, err := testutil.NewApp()
	if err != nil {
		b.Fatal(err)
	}
	defer app.Cleanup()

	var places, tags []string
	for n := range 30 {
		places = append(places, addRecord(b, app, "places", map[string]any{"name": fmt.Sprintf("Hall %d", n), "city": "Perth", "status": "approved"}))
	}
	for n := range 10 {
		tags = append(tags, addRecord(b, app, "tags", map[string]any{"name": fmt.Sprintf("tag%d", n), "status": "approved"}))
	}
	start := time.Now().UTC().Truncate(time.Hour)
	for n := range 300 {
		rule := ""
		if n%10 == 0 {
			rule = "FREQ=WEEKLY"
		}
		addRecord(b, app, "events", map[string]any{
			"title": fmt.Sprintf("Event %d", n), "description": "A friendly community evening.", "status": "published",
			"start_datetime": start.Add(time.Duration(n) * 7 * time.Hour), "recurrence_rule": rule,
			"place": places[n%30], "tags": []string{tags[n%10]},
		})
	}
	for b.Loop() {
		if _, _, err := recurrence.ListExpandedEvents(app, start, start.AddDate(0, 3, 0), "", nil, 1, 20); err != nil {
			b.Fatal(err)
		}
	}
}

func TestListExpandedEventsBoundsFiniteSeries(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	addRecord(t, app, "events", map[string]any{
		"title": "daily", "status": "published",
		"start_datetime": "2027-01-01 10:00:00.000Z", "recurrence_rule": "FREQ=DAILY;COUNT=100000",
	})

	from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	_, total, err := recurrence.ListExpandedEvents(app, from, time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), "", nil, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if limit := int(recurrence.MaxHorizon/(24*time.Hour)) + 1; total > limit {
		t.Errorf("total = %d, want at most %d", total, limit)
	}
}
