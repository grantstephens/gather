package ical

import (
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/tests"
)

func loadZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("timezone %s unavailable: %v", name, err)
	}
	return loc
}

// withLocal sets time.Local, which is what recurrence.Expand and feedZone use,
// for the duration of the test.
func withLocal(t *testing.T, name string) {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("timezone %s unavailable: %v", name, err)
	}
	prev := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = prev })
}

func makeRecurring(t *testing.T, app *tests.TestApp, start, end time.Time, rule, exceptions string) string {
	t.Helper()
	r := createTestEvent(t, app, "Monthly meetup", "", start, end)
	r.Set("recurrence_rule", rule)
	r.Set("recurrence_exceptions", exceptions)
	if err := app.Save(r); err != nil {
		t.Fatalf("save recurring event: %v", err)
	}
	return r.Id
}

func requireContains(t *testing.T, s string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q in:\n%s", w, s)
		}
	}
}

func TestGenerateFeed_RecurringEventUsesTZID(t *testing.T) {
	withLocal(t, "America/Vancouver")
	van := loadZone(t, "America/Vancouver")
	app := newTestApp(t)
	defer app.Cleanup()

	// 19:00 in Vancouver is 02:00 or 03:00 UTC the next day: a UTC DTSTART would make
	// calendars match "2nd Tuesday" against Wednesday's date.
	start := time.Date(2026, 12, 8, 19, 0, 0, 0, van)
	makeRecurring(t, app, start.UTC(), start.Add(2*time.Hour).UTC(), "FREQ=MONTHLY;BYDAY=TU;BYSETPOS=2", "2027-01-12")
	createTestEvent(t, app, "One-off", "", time.Date(2026, 6, 15, 18, 0, 0, 0, time.UTC), time.Time{})

	out, err := GenerateFeed(app, "https://example.com", "")
	if err != nil {
		t.Fatalf("GenerateFeed: %v", err)
	}
	s := string(out)

	requireContains(t, s,
		"X-WR-TIMEZONE:America/Vancouver\r\n",
		"DTSTART;TZID=America/Vancouver:20261208T190000\r\n",
		"DTEND;TZID=America/Vancouver:20261208T210000\r\n",
		"RRULE:FREQ=MONTHLY;BYDAY=TU;BYSETPOS=2\r\n",
		"EXDATE;TZID=America/Vancouver:20270112T190000\r\n",
		// Fixed events stay in UTC.
		"DTSTART:20260615T180000Z\r\n",
		// The observances depend on the installed tzdata, so only the TZID is pinned.
		"BEGIN:VTIMEZONE\r\nTZID:America/Vancouver\r\n",
	)
	if strings.Index(s, "BEGIN:VTIMEZONE") > strings.Index(s, "BEGIN:VEVENT") {
		t.Error("VTIMEZONE should come before the events")
	}
	if strings.Count(s, "BEGIN:VTIMEZONE") != 1 {
		t.Error("want exactly one VTIMEZONE")
	}
}

func TestGenerateFeed_NoVTimezoneWithoutRecurringEvents(t *testing.T) {
	withLocal(t, "America/Vancouver")
	loadZone(t, "America/Vancouver")
	app := newTestApp(t)
	defer app.Cleanup()

	createTestEvent(t, app, "One-off", "", time.Date(2026, 6, 15, 18, 0, 0, 0, time.UTC), time.Time{})
	out, err := GenerateFeed(app, "https://example.com", "")
	if err != nil {
		t.Fatalf("GenerateFeed: %v", err)
	}
	if strings.Contains(string(out), "BEGIN:VTIMEZONE") {
		t.Error("a feed without recurring events needs no VTIMEZONE")
	}
}

func TestGenerateFeed_RecurringEventInUTC(t *testing.T) {
	withLocal(t, "UTC")
	app := newTestApp(t)
	defer app.Cleanup()

	start := time.Date(2026, 6, 15, 18, 0, 0, 0, time.UTC)
	makeRecurring(t, app, start, time.Time{}, "FREQ=WEEKLY", "2026-06-22")

	out, err := GenerateFeed(app, "https://example.com", "")
	if err != nil {
		t.Fatalf("GenerateFeed: %v", err)
	}
	s := string(out)
	requireContains(t, s,
		"DTSTART:20260615T180000Z\r\n",
		// EXDATE carries the occurrence's start time, not midnight.
		"EXDATE:20260622T180000Z\r\n",
	)
	if strings.Contains(s, "VTIMEZONE") || strings.Contains(s, "TZID") {
		t.Error("a UTC server should not emit TZID or VTIMEZONE")
	}
}

func TestGenerateSingleEvent_RecurringUsesTZID(t *testing.T) {
	withLocal(t, "America/Vancouver")
	van := loadZone(t, "America/Vancouver")
	app := newTestApp(t)
	defer app.Cleanup()

	start := time.Date(2026, 12, 8, 19, 0, 0, 0, van)
	id := makeRecurring(t, app, start.UTC(), time.Time{}, "FREQ=MONTHLY;BYDAY=TU;BYSETPOS=2", "")

	out, err := GenerateSingleEvent(app, "https://example.com", id)
	if err != nil {
		t.Fatalf("GenerateSingleEvent: %v", err)
	}
	requireContains(t, string(out),
		"BEGIN:VTIMEZONE\r\nTZID:America/Vancouver\r\n",
		"DTSTART;TZID=America/Vancouver:20261208T190000\r\n",
		"DTEND;TZID=America/Vancouver:20261208T200000\r\n",
	)
}

func TestVTimezone_LastSundayRules(t *testing.T) {
	london := loadZone(t, "Europe/London")
	s := vtimezone(london, time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	requireContains(t, s,
		"BEGIN:DAYLIGHT\r\nDTSTART:20250330T010000\r\nRRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU\r\nTZOFFSETFROM:+0000\r\nTZOFFSETTO:+0100\r\nTZNAME:BST\r\n",
		"BEGIN:STANDARD\r\nDTSTART:20251026T020000\r\nRRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0000\r\nTZNAME:GMT\r\n",
	)
	if n := strings.Count(s, "BEGIN:STANDARD") + strings.Count(s, "BEGIN:DAYLIGHT"); n != 2 {
		t.Errorf("want 2 observances, got %d:\n%s", n, s)
	}
}

func TestVTimezone_NoDST(t *testing.T) {
	tokyo := loadZone(t, "Asia/Tokyo")
	s := vtimezone(tokyo, time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	requireContains(t, s,
		"TZID:Asia/Tokyo\r\n",
		"BEGIN:STANDARD\r\nDTSTART:19700101T000000\r\nTZOFFSETFROM:+0900\r\nTZOFFSETTO:+0900\r\nTZNAME:JST\r\nEND:STANDARD\r\n",
	)
	if strings.Contains(s, "DAYLIGHT") || strings.Contains(s, "RRULE") {
		t.Errorf("Tokyo has no DST:\n%s", s)
	}
}

func TestVTimezone_NthSundayRules(t *testing.T) {
	toronto := loadZone(t, "America/Toronto")
	s := vtimezone(toronto, time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	requireContains(t, s,
		"BEGIN:DAYLIGHT\r\nDTSTART:20250309T020000\r\nRRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=2SU\r\nTZOFFSETFROM:-0500\r\nTZOFFSETTO:-0400\r\nTZNAME:EDT\r\n",
		"BEGIN:STANDARD\r\nDTSTART:20251102T020000\r\nRRULE:FREQ=YEARLY;BYMONTH=11;BYDAY=1SU\r\nTZOFFSETFROM:-0400\r\nTZOFFSETTO:-0500\r\nTZNAME:EST\r\n",
	)
}

func TestVTimezone_ListsIrregularChanges(t *testing.T) {
	// A zone that stops changing (as BC does in recent tzdata) has no yearly
	// rule: the changes are listed, and the last offset holds after them.
	trs := []transition{
		{at: time.Date(2025, 3, 9, 10, 0, 0, 0, time.UTC), from: -8 * 3600, to: -7 * 3600, dst: true},
		{at: time.Date(2025, 11, 2, 9, 0, 0, 0, time.UTC), from: -7 * 3600, to: -8 * 3600},
		{at: time.Date(2026, 3, 8, 10, 0, 0, 0, time.UTC), from: -8 * 3600, to: -7 * 3600, dst: true},
	}
	if _, ok := yearlyRules(trs); ok {
		t.Error("changes that stop after one year should not fit a yearly rule")
	}
}

func TestYearlyRules_SingleChangeIsNotYearly(t *testing.T) {
	// One permanent switch must be listed, not repeated every year.
	trs := []transition{
		{at: time.Date(2026, 3, 8, 10, 0, 0, 0, time.UTC), from: -8 * 3600, to: -7 * 3600, dst: true},
	}
	if _, ok := yearlyRules(trs); ok {
		t.Error("a single transition must not become a yearly rule")
	}
}

func TestFeedZone_FollowsTimeLocal(t *testing.T) {
	withLocal(t, "Europe/London")
	if z := feedZone(time.Local); z == nil || z.String() != "Europe/London" {
		t.Errorf("feedZone(time.Local) = %v, want Europe/London", z)
	}
	withLocal(t, "UTC")
	if z := feedZone(time.Local); z != nil {
		t.Errorf("feedZone(time.Local) = %v, want nil for UTC", z)
	}
}
