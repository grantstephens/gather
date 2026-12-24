package seo

import (
	"time"
	_ "time/tzdata" // the container image may lack zoneinfo
)

// shortDate renders "Sat 10 Oct" in loc.
func shortDate(t time.Time, loc *time.Location) string { return t.In(loc).Format("Mon 2 Jan") }

// longDateTime renders "Saturday 10 October 2026, 7:30 PM" in loc.
func longDateTime(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("Monday 2 January 2006, 3:04 PM")
}

// LongDateTime is longDateTime for other packages, so emails format event times
// exactly like the server-rendered site.
func LongDateTime(t time.Time, loc *time.Location) string { return longDateTime(t, loc) }
