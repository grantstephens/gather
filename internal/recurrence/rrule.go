package recurrence

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/teambition/rrule-go"
)

// MaxHorizon is the furthest we'll expand a never-ending rule. It covers the two
// years Next and the event lifecycle look ahead, so a yearly event isn't lost
// when its next date is 366 days away.
const MaxHorizon = 2 * 366 * 24 * time.Hour

// Limits on the rule parts, so that a submitted rule can neither crash
// rrule-go nor keep it busy.
const (
	maxInterval = 1000
	maxOrdinal  = 5 // BYDAY=5MO, BYSETPOS=-5
)

// maxValues is how many values each comma-separated rule part may list; a part
// that isn't here or in the switch of parseRule is refused.
var maxValues = map[string]int{"BYDAY": 10, "BYMONTHDAY": 31, "BYMONTH": 12, "BYSETPOS": 5}

// NormalizeRule drops surrounding space and a leading "RRULE:", which is part of
// an iCalendar line rather than of the rule.
func NormalizeRule(rule string) string {
	rule = strings.TrimSpace(rule)
	if len(rule) >= 6 && strings.EqualFold(rule[:6], "RRULE:") {
		rule = rule[6:]
	}
	return rule
}

// ruleLine is the rule of a stored value. Older rows may carry a DTSTART line,
// which is ignored: the event's own start is used.
func ruleLine(rule string) string {
	rule = strings.TrimSpace(rule)
	if first, rest, ok := strings.Cut(rule, "\n"); ok && strings.HasPrefix(first, "DTSTART") {
		rule = rest
	}
	return NormalizeRule(rule)
}

// ParseRule parses an RRULE, refusing anything but the parts the site needs,
// repeats more than once a day, and rules that can never match: anyone can
// submit an event, and Expand runs on every listing.
func ParseRule(rule string) (*rrule.ROption, error) {
	line := NormalizeRule(rule)
	if strings.ContainsAny(line, "\r\n") || strings.Contains(strings.ToUpper(line), "DTSTART") {
		return nil, fmt.Errorf("invalid RRULE %q: give the rule only, on one line and without DTSTART", rule)
	}
	opt, _, err := parseRule(line)
	return opt, err
}

// parseRule checks one rule line. UNTIL is returned as written, because what it
// means depends on the zone (see untilWall).
func parseRule(line string) (*rrule.ROption, string, error) {
	fail := func(why string) (*rrule.ROption, string, error) {
		return nil, "", fmt.Errorf("invalid RRULE %q: %s", line, why)
	}

	until := ""
	seen := map[string]bool{}
	var parts []string
	for _, part := range strings.Split(line, ";") {
		key, value, ok := strings.Cut(part, "=")
		if !ok || value == "" || seen[key] {
			return fail("wrong format")
		}
		seen[key] = true
		switch key {
		case "UNTIL":
			until = value
			continue
		case "FREQ", "INTERVAL", "COUNT", "WKST":
		default:
			limit, ok := maxValues[key]
			if !ok {
				return fail(key + " is not supported")
			}
			if strings.Count(value, ",") >= limit {
				return fail("too many values in " + key)
			}
		}
		parts = append(parts, part)
	}

	opt, err := rrule.StrToROption(strings.Join(parts, ";"))
	if err != nil {
		return fail(err.Error())
	}
	if until != "" {
		if opt.Until, err = untilWall(until, time.UTC); err != nil {
			return fail("bad UNTIL")
		}
	}
	switch opt.Freq {
	case rrule.DAILY, rrule.WEEKLY, rrule.MONTHLY, rrule.YEARLY:
	default:
		return fail("events repeat daily at most")
	}
	if seen["INTERVAL"] && (opt.Interval < 1 || opt.Interval > maxInterval) {
		return fail(fmt.Sprintf("INTERVAL must be between 1 and %d", maxInterval))
	}
	if seen["COUNT"] && opt.Count < 1 {
		return fail("COUNT must be at least 1")
	}
	// Bounds of BYMONTH, BYMONTHDAY and the like.
	if _, err := rrule.NewRRule(*opt); err != nil {
		return fail(err.Error())
	}
	if why := neverMatches(opt); why != "" {
		return fail(why)
	}
	return opt, until, nil
}

// neverMatches explains why a rule has no dates, or is empty. rrule-go searches
// such a rule up to the year 9999 on every expansion.
func neverMatches(opt *rrule.ROption) string {
	ordinals := false
	setSize := 0
	for _, day := range opt.Byweekday {
		n := day.N()
		if n < -maxOrdinal || n > maxOrdinal {
			return fmt.Sprintf("BYDAY ordinals must be within %d", maxOrdinal)
		}
		if n != 0 {
			ordinals = true
			setSize++
		} else if opt.Freq == rrule.WEEKLY {
			setSize++
		} else {
			setSize += maxOrdinal
		}
	}
	if ordinals && len(opt.Bymonthday) > 0 {
		return "BYDAY ordinals cannot be combined with BYMONTHDAY"
	}
	if len(opt.Bymonthday) > 0 {
		if opt.Freq == rrule.WEEKLY {
			return "BYMONTHDAY cannot be used with FREQ=WEEKLY"
		}
		setSize = len(opt.Bymonthday)
	}
	if len(opt.Bysetpos) > 0 {
		if opt.Freq == rrule.DAILY {
			return "BYSETPOS cannot be used with FREQ=DAILY"
		}
		for _, pos := range opt.Bysetpos {
			if pos < -maxOrdinal || pos > maxOrdinal || max(pos, -pos) > max(setSize, 1) {
				return "BYSETPOS is out of range"
			}
		}
	}
	if len(opt.Bymonth) > 0 && len(opt.Bymonthday) > 0 {
		possible := false
		for _, month := range opt.Bymonth {
			// 2000 is a leap year, so February counts 29 days.
			days := time.Date(2000, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
			for _, d := range opt.Bymonthday {
				possible = possible || max(d, -d) <= days
			}
		}
		if !possible {
			return "no month has that day"
		}
	}
	// Whether these match depends on the start date, and some starts never do.
	if opt.Freq == rrule.MONTHLY && len(opt.Bymonth) > 0 && opt.Interval > 1 {
		return "BYMONTH cannot be combined with a monthly INTERVAL"
	}
	if opt.Freq == rrule.DAILY && len(opt.Byweekday) > 0 && opt.Interval > 0 && opt.Interval%7 == 0 {
		return "use FREQ=WEEKLY to repeat on a weekday"
	}
	return ""
}

// wallClock is the date and time t shows, as a UTC time.
func wallClock(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// inZone is the instant loc's clocks show wall. A time skipped by a clock change
// stays on its date, even when the change is at midnight.
func inZone(wall time.Time, loc *time.Location) time.Time {
	t := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, loc)
	if t.Day() != wall.Day() && wallClock(t).Before(wall) {
		t = t.Add(time.Hour)
	}
	return t
}

// untilWall is the last wall-clock time in loc that an UNTIL value includes. A
// date, or midnight (which the site's date picker writes), includes that day.
func untilWall(value string, loc *time.Location) (time.Time, error) {
	layout := "20060102T150405Z"
	switch len(value) {
	case len("20060102"):
		layout = "20060102"
	case len("20060102T150405"):
		layout = "20060102T150405"
	}
	t, err := time.Parse(layout, value)
	if err != nil {
		return time.Time{}, err
	}
	if h, m, s := t.Clock(); h == 0 && m == 0 && s == 0 {
		return t.AddDate(0, 0, 1).Add(-time.Second), nil
	}
	if strings.HasSuffix(value, "Z") {
		t = wallClock(t.In(loc))
	}
	return t, nil
}

// Expand returns all occurrence start times for the given RRULE within [rangeStart, rangeEnd].
// For rules without UNTIL or COUNT, expansion is capped at MaxHorizon after rangeStart.
//
// Rules are expanded in loc, the zone the events happen in, so
// BYDAY/BYSETPOS match the calendar day people see and wall-clock times stay
// fixed across DST changes. Returned times are in loc.
func Expand(rule string, dtstart time.Time, rangeStart time.Time, rangeEnd time.Time, loc *time.Location) ([]time.Time, error) {
	opt, until, err := parseRule(ruleLine(rule))
	if err != nil {
		return nil, err
	}
	// rrule-go steps through local midnights, which some zones skip, so it is
	// given wall-clock times in UTC and the results are moved back into loc.
	opt.Dtstart = wallClock(dtstart.In(loc))
	if until != "" {
		if opt.Until, err = untilWall(until, loc); err != nil {
			return nil, fmt.Errorf("invalid RRULE %q: %w", rule, err)
		}
	}

	r, err := rrule.NewRRule(*opt)
	if err != nil {
		return nil, fmt.Errorf("invalid RRULE %q: %w", rule, err)
	}

	// Cap range for open-ended rules
	if until == "" && opt.Count == 0 {
		if maxEnd := rangeStart.Add(MaxHorizon); rangeEnd.After(maxEnd) {
			rangeEnd = maxEnd
		}
	}

	// A day's margin covers the difference between the two clocks.
	walls := r.Between(wallClock(rangeStart.In(loc)).AddDate(0, 0, -1), wallClock(rangeEnd.In(loc)).AddDate(0, 0, 1), true)
	times := walls[:0]
	for _, w := range walls {
		if t := inZone(w, loc); !t.Before(rangeStart) && !t.After(rangeEnd) {
			times = append(times, t)
		}
	}
	return times, nil
}

// ICalRule is the rule as written in an iCalendar feed: UNTIL is spelled out in
// UTC so calendar apps stop on the same day as Expand. It returns "" for a
// rule the site does not expand.
func ICalRule(rule string, loc *time.Location) string {
	line := ruleLine(rule)
	_, until, err := parseRule(line)
	if err != nil {
		return ""
	}
	if until == "" {
		return line
	}
	wall, err := untilWall(until, loc)
	if err != nil {
		return ""
	}
	return strings.Replace(line, "UNTIL="+until, "UNTIL="+inZone(wall, loc).UTC().Format("20060102T150405Z"), 1)
}

var (
	ErrNoOccurrence        = errors.New("occurrence not found")
	ErrOccurrenceCancelled = errors.New("this occurrence has been cancelled")
)

// OnDate returns when the series starts on the given local date (only date's
// year, month and day are used).
func OnDate(rule, exceptions string, start, date time.Time, loc *time.Location) (time.Time, error) {
	day := time.Date(date.Year(), date.Month(), date.Day(), 12, 0, 0, 0, loc)
	times, err := Expand(rule, start, day.Add(-36*time.Hour), day.Add(36*time.Hour), loc)
	if err != nil {
		return time.Time{}, ErrNoOccurrence
	}
	want := day.Format("20060102")
	times = slices.DeleteFunc(times, func(t time.Time) bool { return t.Format("20060102") != want })
	if len(times) == 0 {
		return time.Time{}, ErrNoOccurrence
	}
	if times = FilterExceptions(times, exceptions); len(times) == 0 {
		return time.Time{}, ErrOccurrenceCancelled
	}
	return times[0], nil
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
	parts := make(map[string]string)
	for _, part := range strings.Split(strings.ToUpper(ruleLine(rule)), ";") {
		if key, value, ok := strings.Cut(part, "="); ok {
			parts[key] = value
		}
	}

	interval, _ := strconv.Atoi(parts["INTERVAL"])
	every := func(single, unit string) string {
		if interval > 1 {
			return fmt.Sprintf("Repeats every %d %ss", interval, unit)
		}
		return "Repeats " + single
	}

	switch parts["FREQ"] {
	case "DAILY":
		return every("daily", "day")
	case "WEEKLY":
		if interval == 2 {
			return "Repeats fortnightly"
		}
		return every("weekly", "week")
	case "MONTHLY":
		label := every("monthly", "month")
		if byDay, bySetPos := parts["BYDAY"], parts["BYSETPOS"]; byDay != "" && bySetPos != "" {
			label += fmt.Sprintf(" on the %s %s", ordinalString(bySetPos), dayAbbrevToFull(byDay))
		}
		return label
	case "YEARLY":
		return every("yearly", "year")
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
