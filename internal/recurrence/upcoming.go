package recurrence

import (
	"maps"
	"slices"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/tz"
)

// Occurrence is one dated instance of an event record.
type Occurrence struct {
	Record *core.Record
	Start  time.Time
}

// Next returns when an event next starts, at or after from. For a series that
// is its next date that isn't cancelled, looking up to two years ahead.
func Next(rec *core.Record, from time.Time, loc *time.Location) (time.Time, bool) {
	from = from.Truncate(time.Second)
	start := rec.GetDateTime("start_datetime").Time()
	if rule := rec.GetString("recurrence_rule"); rule != "" && !start.IsZero() {
		if times, err := Expand(rule, start, from, from.AddDate(2, 0, 0), loc); err == nil {
			times = FilterExceptions(times, rec.GetString("recurrence_exceptions"))
			if len(times) == 0 {
				return time.Time{}, false
			}
			return times[0], true
		}
	}
	return start, !start.Before(from)
}

// Upcoming returns the published events matching extra that start at or after
// from, soonest first. Each event appears once, at its next start, so a series
// that began in the past is included while it has dates to come. A limit of 0
// returns everything.
func Upcoming(app core.App, from time.Time, extra string, params dbx.Params, limit int) ([]Occurrence, error) {
	all := dbx.Params{"from": from.UTC().Format("2006-01-02 15:04:05")}
	maps.Copy(all, params)
	if extra != "" {
		extra = " && (" + extra + ")"
	}

	// One-off events are ordered by their stored start, so the database can
	// apply the limit. A series has to be expanded to find its place in line.
	single, err := app.FindRecordsByFilter("events",
		"status = 'published' && recurrence_rule = '' && start_datetime >= {:from}"+extra,
		"start_datetime", limit, 0, all)
	if err != nil {
		return nil, err
	}
	series, err := app.FindRecordsByFilter("events",
		"status = 'published' && recurrence_rule != ''"+extra,
		"start_datetime", 0, 0, all)
	if err != nil {
		return nil, err
	}

	out := make([]Occurrence, 0, len(single)+len(series))
	for _, rec := range single {
		out = append(out, Occurrence{rec, rec.GetDateTime("start_datetime").Time()})
	}
	for _, rec := range series {
		if next, ok := Next(rec, from, tz.Of(app)); ok {
			out = append(out, Occurrence{rec, next})
		}
	}
	slices.SortStableFunc(out, func(a, b Occurrence) int { return a.Start.Compare(b.Start) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Listing is what a subscription feed shows, at most limit of them: the events
// on now or still to come, soonest first, then, while there is room, the most
// recent past ones. Sorting by start date alone would fill a capped feed with
// the events furthest in the future and leave out this week's.
func Listing(app core.App, now time.Time, extra string, params dbx.Params, limit int) ([]Occurrence, error) {
	all := dbx.Params{"from": now.UTC().Format("2006-01-02 15:04:05")}
	maps.Copy(all, params)
	and := ""
	if extra != "" {
		and = " && (" + extra + ")"
	}

	ongoing, err := app.FindRecordsByFilter("events",
		"status = 'published' && recurrence_rule = '' && start_datetime < {:from} && end_datetime >= {:from}"+and,
		"start_datetime", limit, 0, all)
	if err != nil {
		return nil, err
	}
	upcoming, err := Upcoming(app, now, extra, params, limit)
	if err != nil {
		return nil, err
	}

	out := make([]Occurrence, 0, len(ongoing)+len(upcoming))
	for _, rec := range ongoing {
		out = append(out, Occurrence{rec, rec.GetDateTime("start_datetime").Time()})
	}
	out = append(out, upcoming...)
	if len(out) >= limit {
		return out[:limit], nil
	}

	listed := make(map[string]bool, len(out))
	for _, o := range out {
		listed[o.Record.Id] = true
	}
	past, err := app.FindRecordsByFilter("events",
		"status = 'published' && start_datetime < {:from}"+and,
		"-start_datetime", limit, 0, all)
	if err != nil {
		return nil, err
	}
	for _, rec := range past {
		if len(out) == limit {
			break
		}
		if !listed[rec.Id] {
			out = append(out, Occurrence{rec, rec.GetDateTime("start_datetime").Time()})
		}
	}
	return out, nil
}

// ListUpcomingExpanded is one page of Upcoming in the listing API's shape, with
// the total number of events.
func ListUpcomingExpanded(app core.App, from time.Time, extra string, params dbx.Params, page, pageSize int) ([]ExpandedEvent, int, error) {
	all, err := Upcoming(app, from, extra, params, 0)
	if err != nil {
		return nil, 0, err
	}
	total := len(all)
	offset := min(min(page-1, total)*pageSize, total) // a huge page must not overflow
	all = all[offset:min(offset+pageSize, total)]

	records := make([]*core.Record, len(all))
	for i, o := range all {
		records[i] = o.Record
	}
	expandRelations(app, records)

	events := make([]ExpandedEvent, len(all))
	for i, o := range all {
		if o.Record.GetString("recurrence_rule") == "" {
			events[i] = RecordToExpandedPublic(app, o.Record, "", nil)
			continue
		}
		ve := BuildVirtualEvent(o.Record.Id,
			o.Record.GetDateTime("start_datetime").Time(),
			o.Record.GetDateTime("end_datetime").Time(), o.Start)
		events[i] = RecordToExpandedPublic(app, o.Record, ve.ID, &ve)
	}
	return events, total, nil
}
