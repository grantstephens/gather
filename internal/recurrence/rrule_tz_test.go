package recurrence

import (
	"testing"
	"time"
)

// withLocal sets time.Local to the named zone for the duration of the test.
func withLocal(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("timezone %s unavailable: %v", name, err)
	}
	prev := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = prev })
	return loc
}

func TestExpandMonthlyByDayInLocalTimezone(t *testing.T) {
	loc := withLocal(t, "America/Vancouver")

	// 19:00 in Vancouver is 02:00 or 03:00 UTC the next day, so a UTC-based
	// expansion would match "2nd Tuesday" against the wrong date.
	start := time.Date(2026, 12, 8, 19, 0, 0, 0, loc).UTC()
	got, err := Expand("FREQ=MONTHLY;BYDAY=TU;BYSETPOS=2", start, start.Add(-time.Hour), start.AddDate(0, 5, 7), time.Local)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"2026-12-08", "2027-01-12", "2027-02-09", "2027-03-09", "2027-04-13", "2027-05-11"}
	if len(got) != len(want) {
		t.Fatalf("got %d occurrences %v, want %d", len(got), got, len(want))
	}
	for i, occ := range got {
		local := occ.In(loc)
		if d := local.Format("2006-01-02"); d != want[i] {
			t.Errorf("occurrence %d: date %s, want %s", i, d, want[i])
		}
		if local.Hour() != 19 || local.Minute() != 0 {
			t.Errorf("occurrence %d: time %s, want 19:00 local", i, local.Format("15:04"))
		}
	}
}

func TestExpandWeeklyAcrossDST(t *testing.T) {
	loc := withLocal(t, "America/Toronto")

	// DST starts on 2027-03-14; the event should stay at 19:00 local.
	start := time.Date(2027, 3, 9, 19, 0, 0, 0, loc).UTC()
	got, err := Expand("FREQ=WEEKLY", start, start.Add(-time.Hour), start.AddDate(0, 0, 14), time.Local)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 2 {
		t.Fatalf("got %d occurrences, want at least 2 spanning the DST change", len(got))
	}
	for i, occ := range got {
		local := occ.In(loc)
		if local.Hour() != 19 || local.Minute() != 0 {
			t.Errorf("occurrence %d (%s): time %s, want 19:00 local", i, local.Format("2006-01-02"), local.Format("15:04"))
		}
	}
}

func TestExceptionsToLocal(t *testing.T) {
	loc := withLocal(t, "America/Vancouver")
	// 19:00 Vancouver on a Tuesday is Wednesday 03:00 UTC; the exception was saved as the UTC date.
	start := time.Date(2026, 12, 8, 19, 0, 0, 0, loc).UTC()
	got := ExceptionsToLocal(start, "2027-01-13, 2027-02-10")
	if want := "2027-01-12,2027-02-09"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := ExceptionsToLocal(start, ""); got != "" {
		t.Errorf("empty: got %q", got)
	}
}
