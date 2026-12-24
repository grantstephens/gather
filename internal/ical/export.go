package ical

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/grantstephens/gather/internal/recurrence"
	"github.com/grantstephens/gather/internal/tz"

	"github.com/pocketbase/pocketbase/core"
)

func formatICSTime(t time.Time) string {
	return t.UTC().Format("20060102T150405Z")
}

func escapeICS(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, ";", "\\;")
	s = strings.ReplaceAll(s, ",", "\\,")
	s = strings.ReplaceAll(s, "\n", "\\n")
	return s
}

// maxLineOctets is the longest a content line may be, excluding its CRLF
// (RFC 5545 section 3.1).
const maxLineOctets = 75

// foldLine returns line as one or more CRLF-terminated content lines of at
// most 75 octets each. Continuation lines start with a single space, which
// counts towards their length and is removed when the line is unfolded. It
// never splits a multi-byte UTF-8 character.
func foldLine(line string) string {
	var sb strings.Builder
	limit := maxLineOctets
	for len(line) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		sb.WriteString(line[:cut])
		sb.WriteString("\r\n ")
		line = line[cut:]
		limit = maxLineOctets - 1 // reduce to 74 octets after the first line because the initial whitespace counts in the limit
	}
	sb.WriteString(line)
	sb.WriteString("\r\n")
	return sb.String()
}

// maxFeedEvents is far more than a calendar app needs, and bounds the response.
const maxFeedEvents = 1000

func GenerateFeed(app core.App, baseURL string, filter string) ([]byte, error) {
	settings, _ := app.FindFirstRecordByFilter("settings", "id != ''")

	instanceName := "Gather"
	if settings != nil {
		if name := settings.GetString("instance_name"); name != "" {
			instanceName = name
		}
	}

	listed, err := recurrence.Listing(app, time.Now(), filter, nil, maxFeedEvents)
	if err != nil {
		return nil, err
	}

	zone := feedZone(tz.Of(app))
	var body strings.Builder
	var earliest time.Time
	for _, o := range listed {
		event := o.Record
		if writeEvent(&body, event, baseURL, zone) {
			if start := event.GetDateTime("start_datetime").Time(); earliest.IsZero() || start.Before(earliest) {
				earliest = start
			}
		}
	}

	var sb strings.Builder
	sb.WriteString("BEGIN:VCALENDAR\r\n")
	sb.WriteString("VERSION:2.0\r\n")
	sb.WriteString(foldLine(fmt.Sprintf("PRODID:-//%s//Gather//EN", instanceName)))
	sb.WriteString(foldLine("X-WR-CALNAME:" + escapeICS(instanceName)))
	if zone != nil {
		sb.WriteString(fmt.Sprintf("X-WR-TIMEZONE:%s\r\n", zone))
		if !earliest.IsZero() {
			sb.WriteString(vtimezone(zone, earliest, time.Now()))
		}
	}
	sb.WriteString(body.String())
	sb.WriteString("END:VCALENDAR\r\n")
	return []byte(sb.String()), nil
}

func GenerateSingleEvent(app core.App, baseURL string, eventID string) ([]byte, error) {
	event, err := app.FindRecordById("events", eventID)
	if err != nil {
		return nil, err
	}

	settings, _ := app.FindFirstRecordByFilter("settings", "id != ''")
	instanceName := "Gather"
	if settings != nil {
		if name := settings.GetString("instance_name"); name != "" {
			instanceName = name
		}
	}

	zone := feedZone(tz.Of(app))
	var body strings.Builder
	usesZone := writeEvent(&body, event, baseURL, zone)

	var sb strings.Builder
	sb.WriteString("BEGIN:VCALENDAR\r\n")
	sb.WriteString("VERSION:2.0\r\n")
	sb.WriteString(foldLine(fmt.Sprintf("PRODID:-//%s//Gather//EN", instanceName)))
	if usesZone {
		sb.WriteString(vtimezone(zone, event.GetDateTime("start_datetime").Time(), time.Now()))
	}
	sb.WriteString(body.String())
	sb.WriteString("END:VCALENDAR\r\n")

	return []byte(sb.String()), nil
}

// writeEvent writes one VEVENT. A recurring event is written in zone, when
// there is one, so clients expand its RRULE on the same local dates as
// recurrence.Expand (a UTC DTSTART shifts evening events west of UTC to the
// wrong day). It reports whether it used zone, which then needs a VTIMEZONE.
func writeEvent(sb *strings.Builder, event *core.Record, baseURL string, zone *time.Location) bool {
	startTime := event.GetDateTime("start_datetime").Time()
	endTime := event.GetDateTime("end_datetime").Time()
	if endTime.IsZero() {
		endTime = startTime.Add(time.Hour)
	}
	rrule := event.GetString("recurrence_rule")
	usesZone := rrule != "" && zone != nil

	// Fixed instants are exact in UTC; only a repeating rule needs a zone.
	formatTime := formatICSTime
	prefix := ":"
	if usesZone {
		prefix = ";TZID=" + zone.String() + ":"
		formatTime = func(t time.Time) string { return t.In(zone).Format("20060102T150405") }
	}

	sb.WriteString("BEGIN:VEVENT\r\n")
	sb.WriteString(foldLine(fmt.Sprintf("UID:%s@%s", event.Id, baseURL)))
	sb.WriteString(fmt.Sprintf("DTSTAMP:%s\r\n", formatICSTime(event.GetDateTime("created").Time())))
	sb.WriteString("DTSTART" + prefix + formatTime(startTime) + "\r\n")
	sb.WriteString("DTEND" + prefix + formatTime(endTime) + "\r\n")
	if rrule != "" {
		sb.WriteString(foldLine("RRULE:" + rrule))
		// Exceptions are occurrence dates as shown locally. EXDATE must match an
		// occurrence's start exactly, so it carries the series' start time.
		loc := time.UTC
		if usesZone {
			loc = zone
		}
		local := startTime.In(loc)
		for _, ex := range strings.Split(event.GetString("recurrence_exceptions"), ",") {
			d, err := time.Parse("2006-01-02", strings.TrimSpace(ex))
			if err != nil {
				continue
			}
			occ := time.Date(d.Year(), d.Month(), d.Day(), local.Hour(), local.Minute(), local.Second(), 0, local.Location())
			sb.WriteString("EXDATE" + prefix + formatTime(occ) + "\r\n")
		}
	}
	sb.WriteString(foldLine("SUMMARY:" + escapeICS(event.GetString("title"))))

	if desc := event.GetString("description"); desc != "" {
		desc = stripHTML(desc)
		sb.WriteString(foldLine("DESCRIPTION:" + escapeICS(desc)))
	}

	sb.WriteString(foldLine(fmt.Sprintf("URL:%s/event/%s", baseURL, event.Id)))
	sb.WriteString("END:VEVENT\r\n")
	return usesZone
}

func stripHTML(s string) string {
	var result strings.Builder
	inTag := false
	for _, r := range s {
		if r == '<' {
			inTag = true
		} else if r == '>' {
			inTag = false
		} else if !inTag {
			result.WriteRune(r)
		}
	}
	return result.String()
}
