package recurrence

import (
	"fmt"
	"strings"
	"time"

	"github.com/teambition/rrule-go"
)

// MaxHorizon is the furthest we'll expand a never-ending rule. It covers the two
// years Next and the event lifecycle look ahead, so a yearly event isn't lost
// when its next date is 366 days away.
const MaxHorizon = 2 * 366 * 24 * time.Hour

// ParseRule parses an RRULE, refusing ones that repeat more than once a day:
// anyone can submit an event, and a by-the-second rule expands to tens of
// millions of dates.
func ParseRule(rule string) (*rrule.ROption, error) {
	opt, err := rrule.StrToROption(rule)
	if err != nil {
		return nil, fmt.Errorf("invalid RRULE %q: %w", rule, err)
	}
	switch opt.Freq {
	case rrule.DAILY, rrule.WEEKLY, rrule.MONTHLY, rrule.YEARLY:
	default:
		return nil, fmt.Errorf("invalid RRULE %q: events repeat daily at most", rule)
	}
	if len(opt.Byhour)+len(opt.Byminute)+len(opt.Bysecond) > 0 {
		return nil, fmt.Errorf("invalid RRULE %q: events repeat daily at most", rule)
	}
	return opt, nil
}

// Expand returns all occurrence start times for the given RRULE within [rangeStart, rangeEnd).
// For rules without UNTIL or COUNT, expansion is capped at MaxHorizon after rangeStart.
//
// Rules are expanded in loc, the zone the events happen in, so
// BYDAY/BYSETPOS match the calendar day people see and wall-clock times stay
// fixed across DST changes. Returned times are in loc.
func Expand(rule string, dtstart time.Time, rangeStart time.Time, rangeEnd time.Time, loc *time.Location) ([]time.Time, error) {
	opt, err := ParseRule(rule)
	if err != nil {
		return nil, err
	}
	opt.Dtstart = dtstart.In(loc)

	r, err := rrule.NewRRule(*opt)
	if err != nil {
		return nil, fmt.Errorf("invalid RRULE %q: %w", rule, err)
	}

	// Cap range for open-ended rules
	// Parse rule parts to check for UNTIL/COUNT
	ruleParts := make(map[string]string)
	for _, part := range strings.Split(strings.ToUpper(rule), ";") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) == 2 {
			ruleParts[kv[0]] = kv[1]
		}
	}
	hasEnd := ruleParts["UNTIL"] != "" || ruleParts["COUNT"] != ""
	effectiveEnd := rangeEnd
	if !hasEnd {
		maxEnd := rangeStart.Add(MaxHorizon)
		if effectiveEnd.After(maxEnd) {
			effectiveEnd = maxEnd
		}
	}

	return r.Between(rangeStart, effectiveEnd, true), nil
}

// FilterExceptions removes dates listed in the comma-separated exceptions string.
// Exceptions are ISO date strings (YYYY-MM-DD) compared against occurrence dates.
func FilterExceptions(times []time.Time, exceptions string) []time.Time {
	if exceptions == "" {
		return times
	}

	exSet := make(map[string]bool)
	for _, ex := range strings.Split(exceptions, ",") {
		exSet[strings.TrimSpace(ex)] = true
	}

	filtered := make([]time.Time, 0, len(times))
	for _, t := range times {
		dateStr := t.Format("2006-01-02")
		if !exSet[dateStr] {
			filtered = append(filtered, t)
		}
	}
	return filtered
}

// HumanLabel returns a human-readable description of an RRULE string.
func HumanLabel(rule string) string {
	upper := strings.ToUpper(rule)
	parts := make(map[string]string)
	for _, part := range strings.Split(upper, ";") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) == 2 {
			parts[kv[0]] = kv[1]
		}
	}

	freq := parts["FREQ"]
	interval := parts["INTERVAL"]
	byDay := parts["BYDAY"]
	bySetPos := parts["BYSETPOS"]

	switch freq {
	case "DAILY":
		return "Repeats daily"
	case "WEEKLY":
		if interval == "2" {
			return "Repeats fortnightly"
		}
		return "Repeats weekly"
	case "MONTHLY":
		if byDay != "" && bySetPos != "" {
			ordinal := ordinalString(bySetPos)
			dayName := dayAbbrevToFull(byDay)
			return fmt.Sprintf("Repeats monthly on the %s %s", ordinal, dayName)
		}
		return "Repeats monthly"
	case "YEARLY":
		return "Repeats yearly"
	}

	return "Repeats"
}

// BuildRule constructs an RRULE string from structured UI parameters.
func BuildRule(freq string, interval int, byDay string, bySetPos int, until *time.Time, count int) string {
	parts := []string{"FREQ=" + strings.ToUpper(freq)}

	if interval > 1 {
		parts = append(parts, fmt.Sprintf("INTERVAL=%d", interval))
	}
	if byDay != "" {
		parts = append(parts, "BYDAY="+strings.ToUpper(byDay))
	}
	if bySetPos != 0 {
		parts = append(parts, fmt.Sprintf("BYSETPOS=%d", bySetPos))
	}
	if until != nil {
		parts = append(parts, "UNTIL="+until.UTC().Format("20060102T150405Z"))
	}
	if count > 0 {
		parts = append(parts, fmt.Sprintf("COUNT=%d", count))
	}

	return strings.Join(parts, ";")
}

func ordinalString(s string) string {
	switch s {
	case "1":
		return "1st"
	case "2":
		return "2nd"
	case "3":
		return "3rd"
	case "4":
		return "4th"
	case "5":
		return "5th"
	case "-1":
		return "last"
	default:
		return s + "th"
	}
}

func dayAbbrevToFull(abbrev string) string {
	switch abbrev {
	case "MO":
		return "Monday"
	case "TU":
		return "Tuesday"
	case "WE":
		return "Wednesday"
	case "TH":
		return "Thursday"
	case "FR":
		return "Friday"
	case "SA":
		return "Saturday"
	case "SU":
		return "Sunday"
	default:
		return abbrev
	}
}

// ExceptionsToLocal converts exception dates saved while occurrences were
// expanded in UTC to the local dates they are matched against now. Each
// exception names the occurrence at that UTC date and start's UTC time of day;
// the result is the local date of that same instant.
func ExceptionsToLocal(start time.Time, exceptions string) string {
	if exceptions == "" {
		return exceptions
	}
	start = start.UTC()
	parts := strings.Split(exceptions, ",")
	for i, ex := range parts {
		d, err := time.Parse("2006-01-02", strings.TrimSpace(ex))
		if err != nil {
			continue
		}
		occ := time.Date(d.Year(), d.Month(), d.Day(), start.Hour(), start.Minute(), start.Second(), 0, time.UTC)
		parts[i] = occ.In(time.Local).Format("2006-01-02")
	}
	return strings.Join(parts, ",")
}
