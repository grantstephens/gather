package seo

import (
	"time"

	"github.com/grantstephens/gather/internal/recurrence"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// AllRecords pages through FindRecordsByFilter so callers are never silently
// capped (the old sitemap stopped at 500 events).
func AllRecords(app core.App, collection, filter, sort string, params ...dbx.Params) ([]*core.Record, error) {
	const page = 200
	var out []*core.Record
	for offset := 0; ; offset += page {
		recs, err := app.FindRecordsByFilter(collection, filter, sort, page, offset, params...)
		if err != nil {
			return nil, err
		}
		out = append(out, recs...)
		if len(recs) < page {
			return out, nil
		}
	}
}

// upcomingEvents are the published events with a date still to come.
func upcomingEvents(app core.App, now time.Time) []*core.Record {
	occurrences, _ := recurrence.Upcoming(app, now, "", nil, 0)
	evs := make([]*core.Record, len(occurrences))
	for i, o := range occurrences {
		evs[i] = o.Record
	}
	return evs
}

// activePlacesAndTags are the approved places and tags used by at least one of
// the upcoming events, which are exactly those whose page exists (others 404).
func activePlacesAndTags(app core.App, upcoming []*core.Record) (places, tags []*core.Record) {
	placeIDs, tagIDs := map[string]bool{}, map[string]bool{}
	for _, ev := range upcoming {
		placeIDs[ev.GetString("place")] = true
		for _, t := range ev.GetStringSlice("tags") {
			tagIDs[t] = true
		}
	}
	return approvedIn(app, "places", placeIDs), approvedIn(app, "tags", tagIDs)
}

// approvedIn returns the approved records of collection whose id is in ids, by name.
func approvedIn(app core.App, collection string, ids map[string]bool) []*core.Record {
	all, _ := AllRecords(app, collection, "status = 'approved'", "name")
	var out []*core.Record
	for _, r := range all {
		if ids[r.Id] {
			out = append(out, r)
		}
	}
	return out
}

// PlaceRef is what appears in a place URL: the slug when set, else the record id.
func PlaceRef(place *core.Record) string {
	if s := place.GetString("slug"); s != "" {
		return s
	}
	return place.Id
}

// PicksHidden reports whether the admin has turned Weekend Picks off, in which case
// crawler pages, the sitemap and links leave picks out.
func PicksHidden(app core.App) bool {
	settings, err := app.FindFirstRecordByFilter("settings", "")
	return err == nil && !settings.GetBool("weekend_picks_enabled")
}
