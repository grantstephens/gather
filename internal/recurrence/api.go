package recurrence

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/grantstephens/gather/internal/tz"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// VirtualEvent holds the shifted dates for a recurring event occurrence.
type VirtualEvent struct {
	ID          string
	BaseEventID string
	Start       time.Time
	End         time.Time
}

// BuildVirtualEvent creates a VirtualEvent by shifting dates to an occurrence date.
func BuildVirtualEvent(baseID string, originalStart, originalEnd time.Time, occurrenceStart time.Time) VirtualEvent {
	ve := VirtualEvent{
		ID:          fmt.Sprintf("%s__%s", baseID, occurrenceStart.Format("20060102")),
		BaseEventID: baseID,
		Start:       occurrenceStart,
	}
	if !originalEnd.IsZero() {
		ve.End = occurrenceStart.Add(originalEnd.Sub(originalStart))
	}
	return ve
}

// ParseVirtualID splits a synthetic ID into base event ID and date string.
func ParseVirtualID(id string) (baseID string, dateStr string, ok bool) {
	parts := strings.SplitN(id, "__", 2)
	if len(parts) != 2 || len(parts[1]) != 8 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// ExpandedEvent is the JSON shape returned by the events listing API.
type ExpandedEvent struct {
	ID                   string `json:"id"`
	BaseEventID          string `json:"base_event_id,omitempty"`
	Slug                 string `json:"slug,omitempty"`
	Title                string `json:"title"`
	Description          string `json:"description"`
	StartDatetime        string `json:"start_datetime"`
	EndDatetime          string `json:"end_datetime,omitempty"`
	Place                string `json:"place,omitempty"`
	Tags                 any    `json:"tags,omitempty"`
	Image                string `json:"image,omitempty"`
	CollectionID         string `json:"collectionId,omitempty"`
	Author               string `json:"author,omitempty"`
	Status               string `json:"status"`
	RecurrenceRule       string `json:"recurrence_rule,omitempty"`
	RecurrenceExceptions string `json:"recurrence_exceptions,omitempty"`
	RecurrenceLabel      string `json:"recurrence_label,omitempty"`
	Expand               any    `json:"expand,omitempty"`
}

// expandRelations loads the places and tags of records with one query each. A
// relation that can't be loaded is left out of the listing.
func expandRelations(app core.App, records []*core.Record) {
	if failed := app.ExpandRecords(records, []string{"place", "tags"}, nil); len(failed) > 0 {
		app.Logger().Warn("failed to load event relations", "errors", failed)
	}
}

// maxTagFilters bounds the query built from a public request.
const maxTagFilters = 20

// ClampRange keeps a requested listing range within a year before and two years
// after now: every series is expanded from its first date up to the range.
func ClampRange(now, start, end time.Time) (time.Time, time.Time) {
	earliest, latest := now.AddDate(-1, 0, 0), now.AddDate(2, 0, 0)
	clamp := func(t time.Time) time.Time {
		if t.Before(earliest) {
			return earliest
		}
		if t.After(latest) {
			return latest
		}
		return t
	}
	return clamp(start), clamp(end)
}

// ListExpandedEvents fetches published events in a date range, expanding recurring events.
func ListExpandedEvents(app core.App, rangeStart, rangeEnd time.Time, town string, tagIDs []string, page, pageSize int) ([]ExpandedEvent, int, error) {
	var extraFilters []string
	params := dbx.Params{}
	if town != "" {
		extraFilters = append(extraFilters, "place.city = {:town}")
		params["town"] = town
	}
	// An event with any of the selected tags matches.
	var tagFilters []string
	for i, tagID := range tagIDs[:min(len(tagIDs), maxTagFilters)] {
		key := fmt.Sprintf("tag%d", i)
		tagFilters = append(tagFilters, "tags.id ?= {:"+key+"}")
		params[key] = tagID
	}
	if len(tagFilters) > 0 {
		extraFilters = append(extraFilters, "("+strings.Join(tagFilters, " || ")+")")
	}
	extraFilter := strings.Join(extraFilters, " && ")

	filters := []string{
		"status = 'published'",
		"recurrence_rule = ''",
		fmt.Sprintf("start_datetime >= '%s'", rangeStart.UTC().Format("2006-01-02 15:04:05")),
		fmt.Sprintf("start_datetime <= '%s'", rangeEnd.UTC().Format("2006-01-02 15:04:05")),
	}
	if extraFilter != "" {
		filters = append(filters, extraFilter)
	}

	regularEvents, err := app.FindRecordsByFilter("events", strings.Join(filters, " && "), "start_datetime", 0, 0, params)
	if err != nil {
		return nil, 0, err
	}

	recurFilters := []string{
		"status = 'published'",
		"recurrence_rule != ''",
		fmt.Sprintf("start_datetime <= '%s'", rangeEnd.UTC().Format("2006-01-02 15:04:05")),
	}
	if extraFilter != "" {
		recurFilters = append(recurFilters, extraFilter)
	}

	recurringEvents, err := app.FindRecordsByFilter("events", strings.Join(recurFilters, " && "), "start_datetime", 0, 0, params)
	if err != nil {
		return nil, 0, err
	}

	// Order and paginate bare occurrences first: building an ExpandedEvent
	// queries the event's place and tags, so only the requested page gets that.
	type entry struct {
		rec   *core.Record
		start time.Time
		ve    *VirtualEvent // nil for a one-off event
	}
	entries := make([]entry, 0, len(regularEvents))

	for _, rec := range regularEvents {
		entries = append(entries, entry{rec: rec, start: rec.GetDateTime("start_datetime").Time()})
	}

	// The range comes from the caller; a long series is not expanded past the
	// horizon however far away its end is.
	seriesEnd := rangeEnd
	if limit := rangeStart.Add(MaxHorizon); seriesEnd.After(limit) {
		seriesEnd = limit
	}

	for _, rec := range recurringEvents {
		rule := rec.GetString("recurrence_rule")
		exceptions := rec.GetString("recurrence_exceptions")
		start := rec.GetDateTime("start_datetime").Time()

		occurrences, err := Expand(rule, start, rangeStart, seriesEnd, tz.Of(app))
		if err != nil {
			continue
		}
		occurrences = FilterExceptions(occurrences, exceptions)

		end := rec.GetDateTime("end_datetime").Time()
		for _, occ := range occurrences {
			ve := BuildVirtualEvent(rec.Id, start, end, occ)
			entries = append(entries, entry{rec: rec, start: occ, ve: &ve})
		}
	}

	// Stable, so events starting together stay on the same page between requests.
	slices.SortStableFunc(entries, func(a, b entry) int { return a.start.Compare(b.start) })

	total := len(entries)
	offset := min(min(page-1, total)*pageSize, total) // a huge page must not overflow
	entries = entries[offset:min(offset+pageSize, total)]

	records := make([]*core.Record, len(entries))
	for i, e := range entries {
		records[i] = e.rec
	}
	expandRelations(app, records)

	events := make([]ExpandedEvent, len(entries))
	for i, e := range entries {
		id := ""
		if e.ve != nil {
			id = e.ve.ID
		}
		events[i] = RecordToExpandedPublic(app, e.rec, id, e.ve)
	}

	return events, total, nil
}

// RecordToExpandedPublic converts a PocketBase record to ExpandedEvent JSON shape,
// optionally overriding dates from a VirtualEvent. Expands place and tag relations.
func RecordToExpandedPublic(app core.App, rec *core.Record, virtualID string, ve *VirtualEvent) ExpandedEvent {
	e := ExpandedEvent{
		ID:                   rec.Id,
		Slug:                 rec.GetString("slug"),
		Title:                rec.GetString("title"),
		Description:          rec.GetString("description"),
		StartDatetime:        rec.GetDateTime("start_datetime").Time().UTC().Format("2006-01-02 15:04:05.000Z"),
		Place:                rec.GetString("place"),
		Tags:                 rec.Get("tags"),
		Image:                rec.GetString("image"),
		CollectionID:         rec.Collection().Id,
		Author:               rec.GetString("author"),
		Status:               rec.GetString("status"),
		RecurrenceRule:       rec.GetString("recurrence_rule"),
		RecurrenceExceptions: rec.GetString("recurrence_exceptions"),
	}

	if endTime := rec.GetDateTime("end_datetime").Time(); !endTime.IsZero() {
		e.EndDatetime = endTime.UTC().Format("2006-01-02 15:04:05.000Z")
	}

	if e.RecurrenceRule != "" {
		e.RecurrenceLabel = HumanLabel(e.RecurrenceRule)
	}

	if ve != nil {
		e.ID = virtualID
		e.BaseEventID = ve.BaseEventID
		e.StartDatetime = ve.Start.UTC().Format("2006-01-02 15:04:05.000Z")
		if !ve.End.IsZero() {
			e.EndDatetime = ve.End.UTC().Format("2006-01-02 15:04:05.000Z")
		}
	}

	// Expand relations, unless a listing has already loaded them for its page
	if len(rec.Expand()) == 0 {
		expandRelations(app, []*core.Record{rec})
	}
	expand := make(map[string]any)
	if place := rec.ExpandedOne("place"); place != nil {
		loc := place.GetGeoPoint("location")
		expand["place"] = map[string]any{
			"id":       place.Id,
			"name":     place.GetString("name"),
			"address":  place.GetString("address"),
			"city":     place.GetString("city"),
			"location": map[string]any{"lat": loc.Lat, "lon": loc.Lon},
			"status":   place.GetString("status"),
		}
	}
	if tags := rec.ExpandedAll("tags"); len(tags) > 0 {
		tagList := make([]map[string]any, len(tags))
		for i, tag := range tags {
			tagList[i] = map[string]any{
				"id":     tag.Id,
				"name":   tag.GetString("name"),
				"color":  tag.GetString("color"),
				"status": tag.GetString("status"),
			}
		}
		expand["tags"] = tagList
	}
	if len(expand) > 0 {
		e.Expand = expand
	}

	return e
}
