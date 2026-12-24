package recurrence_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/grantstephens/gather/internal/recurrence"
	"github.com/grantstephens/gather/internal/testutil"
	"github.com/grantstephens/gather/internal/tz"
)

func TestListingPutsCurrentAndUpcomingEventsFirst(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	tz.Set(app, time.UTC)

	event := func(title, start, end, rule string) {
		addRecord(t, app, "events", map[string]any{
			"title": title, "description": title, "status": "published",
			"start_datetime": start, "end_datetime": end, "recurrence_rule": rule,
		})
	}
	event("far", "2028-01-01 10:00:00.000Z", "", "")
	event("soon", "2027-03-03 10:00:00.000Z", "", "")
	event("old", "2027-01-01 10:00:00.000Z", "", "")
	event("recent", "2027-02-20 10:00:00.000Z", "", "")
	event("exhibition", "2027-02-01 10:00:00.000Z", "2027-04-01 10:00:00.000Z", "")
	event("weekly", "2027-01-05 10:00:00.000Z", "", "FREQ=WEEKLY")

	now := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	for limit, want := range map[int][]string{
		3:   {"exhibition 02-01", "weekly 03-02", "soon 03-03"},
		100: {"exhibition 02-01", "weekly 03-02", "soon 03-03", "far 01-01", "recent 02-20", "old 01-01"},
	} {
		occurrences, err := recurrence.Listing(app, now, "", nil, limit)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, o := range occurrences {
			got = append(got, o.Record.GetString("title")+" "+o.Start.Format("01-02"))
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("limit %d: got %v, want %v", limit, got, want)
		}
	}
}

func TestListExpandedEventsByTownName(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()

	towns := []string{"Perth", "Bo'ness", "Dún Laoghaire"}
	for _, town := range towns {
		place := addRecord(t, app, "places", map[string]any{"name": "Hall in " + town, "city": town, "status": "approved"})
		addRecord(t, app, "events", map[string]any{
			"title": town, "description": town, "status": "published", "place": place,
			"start_datetime": "2027-03-03 10:00:00.000Z",
		})
	}

	from := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	for _, town := range towns {
		events, total, err := recurrence.ListExpandedEvents(app, from, from.AddDate(0, 1, 0), town, nil, 1, 20)
		if err != nil {
			t.Fatal(err)
		}
		if total != 1 || events[0].Title != town {
			t.Errorf("%s: got %d events %v", town, total, events)
		}
	}
}
