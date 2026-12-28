package recurrence_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/grantstephens/gather/internal/recurrence"
	"github.com/grantstephens/gather/internal/testutil"
	"github.com/grantstephens/gather/internal/tz"
)

func dates(times []time.Time) []string {
	out := make([]string, len(times))
	for i, t := range times {
		out[i] = t.Format("2006-01-02 15:04")
	}
	return out
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestParseRuleRefusesDangerousAndImpossibleRules(t *testing.T) {
	for _, rule := range []string{
		"FREQ=MONTHLY;BYDAY=-10MO",
		"FREQ=MONTHLY;BYDAY=53MO",
		"FREQ=YEARLY;BYEASTER=1000",
		"FREQ=MONTHLY;INTERVAL=9223372036854775807",
		"FREQ=WEEKLY;INTERVAL=2635249153387078802",
		"FREQ=YEARLY;BYYEARDAY=1",
		"FREQ=YEARLY;BYWEEKNO=1",
		"FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30",
		"FREQ=DAILY;BYSETPOS=2",
		"FREQ=WEEKLY;BYSETPOS=2",
		"FREQ=MONTHLY;BYMONTHDAY=40",
		"FREQ=YEARLY;BYMONTH=1,1,1,1,1,1,1,1,1,1,1,1,1",
		"FREQ=WEEKLY\nRRULE:FREQ=DAILY",
		"DTSTART:20260101T000000Z\nRRULE:FREQ=WEEKLY",
		"FREQ=WEEKLY;UNTIL=soon",
	} {
		if _, err := recurrence.ParseRule(rule); err == nil {
			t.Errorf("%q was accepted", rule)
		}
	}
	for _, rule := range []string{
		"RRULE:FREQ=WEEKLY",
		"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,TH",
		"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1",
		"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1",
		"FREQ=MONTHLY;BYDAY=2TU;COUNT=3",
		"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29",
	} {
		if _, err := recurrence.ParseRule(rule); err != nil {
			t.Errorf("%q: %v", rule, err)
		}
	}
}

func TestUntilIncludesTheChosenDay(t *testing.T) {
	loc := zone(t, "Europe/London")
	start := time.Date(2026, 6, 16, 18, 0, 0, 0, loc)
	for _, until := range []string{"20260630T000000Z", "20260630", "20260630T180000"} {
		rule := "FREQ=WEEKLY;UNTIL=" + until
		times, err := recurrence.Expand(rule, start, start, start.AddDate(1, 0, 0), loc)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"2026-06-16 18:00", "2026-06-23 18:00", "2026-06-30 18:00"}; !slices.Equal(dates(times), want) {
			t.Errorf("%s: %v", until, dates(times))
		}
	}
	if got, want := recurrence.ICalRule("RRULE:FREQ=WEEKLY;UNTIL=20260630", loc), "FREQ=WEEKLY;UNTIL=20260630T225959Z"; got != want {
		t.Errorf("ICalRule = %q, want %q", got, want)
	}
}

func TestExpandKeepsDatesWhenClocksChangeAtMidnight(t *testing.T) {
	loc := zone(t, "America/Santiago") // 6 September 2026 has no 00:00
	start := time.Date(2026, 8, 30, 19, 0, 0, 0, loc)
	times, err := recurrence.Expand("FREQ=WEEKLY;COUNT=2", start, start, start.AddDate(0, 1, 0), loc)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"2026-08-30 19:00", "2026-09-06 19:00"}; !slices.Equal(dates(times), want) {
		t.Errorf("weekly: %v", dates(times))
	}
	start = time.Date(2026, 9, 5, 0, 0, 0, 0, loc)
	times, err = recurrence.Expand("FREQ=DAILY;COUNT=3", start, start, start.AddDate(0, 1, 0), loc)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"2026-09-05 00:00", "2026-09-06 01:00", "2026-09-07 00:00"}; !slices.Equal(dates(times), want) {
		t.Errorf("daily: %v", dates(times))
	}
}

func TestOnDateMidnightSeries(t *testing.T) {
	loc := time.UTC
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, loc)
	day := time.Date(2027, 1, 7, 0, 0, 0, 0, loc)
	if _, err := recurrence.OnDate("FREQ=DAILY", "2027-01-07", start, day, loc); !errors.Is(err, recurrence.ErrOccurrenceCancelled) {
		t.Errorf("cancelled day: %v", err)
	}
	// Thursday's midnight event must not answer for Wednesday.
	if _, err := recurrence.OnDate("FREQ=WEEKLY", "", day, day.AddDate(0, 0, -1), loc); !errors.Is(err, recurrence.ErrNoOccurrence) {
		t.Errorf("day before: %v", err)
	}
	got, err := recurrence.OnDate("FREQ=DAILY", "", start, day, loc)
	if err != nil || !got.Equal(day) {
		t.Errorf("OnDate = %v, %v", got, err)
	}
}

func TestHumanLabelShowsInterval(t *testing.T) {
	for rule, want := range map[string]string{
		"FREQ=DAILY;INTERVAL=2":                       "Repeats every 2 days",
		"FREQ=WEEKLY;INTERVAL=2":                      "Repeats fortnightly",
		"FREQ=WEEKLY;INTERVAL=3":                      "Repeats every 3 weeks",
		"FREQ=MONTHLY;INTERVAL=3":                     "Repeats every 3 months",
		"FREQ=MONTHLY;INTERVAL=2;BYDAY=TU;BYSETPOS=2": "Repeats every 2 months on the 2nd Tuesday",
		"RRULE:FREQ=YEARLY":                           "Repeats yearly",
	} {
		if got := recurrence.HumanLabel(rule); got != want {
			t.Errorf("%s: %q, want %q", rule, got, want)
		}
	}
}

func TestClampRange(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	start, end := recurrence.ClampRange(now, now.AddDate(-100, 0, 0), now.AddDate(8000, 0, 0))
	if !start.Equal(now.AddDate(-1, 0, 0)) || !end.Equal(now.AddDate(2, 0, 0)) {
		t.Errorf("got %v - %v", start, end)
	}
}

func TestListExpandedEventsMatchesAnyTag(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	tz.Set(app, time.UTC)

	a := addRecord(t, app, "tags", map[string]any{"name": "a", "status": "approved"})
	b := addRecord(t, app, "tags", map[string]any{"name": "b", "status": "approved"})
	for title, tags := range map[string][]string{"both": {a, b}, "a": {a}, "b": {b}, "none": nil} {
		addRecord(t, app, "events", map[string]any{
			"title": title, "description": title, "status": "published",
			"start_datetime": "2027-03-02 10:00:00.000Z", "tags": tags,
		})
	}
	from := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	events, total, err := recurrence.ListExpandedEvents(app, from, from.AddDate(0, 1, 0), "", []string{a, b}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(events) != 3 {
		t.Errorf("total = %d, items = %d, want 3", total, len(events))
	}
}
