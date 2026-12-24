package ical

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// feedZone is the zone recurring events are written in: the app's zone, which is
// what recurrence.Expand uses, so the feed and the site agree on dates. It
// returns nil when that zone is UTC, and recurring events are then written in UTC.
//
// time.Local is only named "Local" when TZ is unset, so the zone's IANA name
// is recovered from /etc/localtime or /etc/timezone when possible. If it
// can't be, time.Local itself is used and VTIMEZONE carries the rules.
func feedZone(loc *time.Location) *time.Location {
	if loc.String() == "Local" {
		if name := hostZoneName(); name != "" {
			if l, err := time.LoadLocation(name); err == nil {
				loc = l
			}
		}
	}
	if isUTC(loc) {
		return nil
	}
	return loc
}

// hostZoneName reads the system zone name: the /etc/localtime symlink target,
// or /etc/timezone when /etc/localtime is a plain file (common in containers).
func hostZoneName() string {
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(link, "zoneinfo/"); i >= 0 {
			return link[i+len("zoneinfo/"):]
		}
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

// isUTC reports whether loc has no offset from UTC at either solstice.
func isUTC(loc *time.Location) bool {
	y := time.Now().Year()
	for _, m := range []time.Month{time.January, time.July} {
		if _, off := time.Date(y, m, 1, 0, 0, 0, 0, loc).Zone(); off != 0 {
			return false
		}
	}
	return true
}

// transition is one change of a zone's UTC offset.
type transition struct {
	at       time.Time // the instant of the change
	from, to int       // UTC offsets in seconds before and after
	name     string    // abbreviation after the change, e.g. PDT
	dst      bool      // daylight time after the change
}

// wall is the local clock time just before the change, which is how
// VTIMEZONE observances give their DTSTART.
func (tr transition) wall() time.Time {
	return tr.at.In(time.FixedZone("", tr.from))
}

func (tr transition) sameKind(o transition) bool {
	return tr.from == o.from && tr.to == o.to && tr.dst == o.dst
}

// transitions lists loc's offset changes in the years [from, to].
func transitions(loc *time.Location, from, to int) []transition {
	var out []transition
	t := time.Date(from, 1, 1, 0, 0, 0, 0, loc)
	end := time.Date(to+1, 1, 1, 0, 0, 0, 0, loc)
	_, prev := t.Zone()
	for t.Before(end) {
		next := t.Add(24 * time.Hour)
		if _, off := next.Zone(); off != prev {
			lo, hi := t, next
			for hi.Sub(lo) > time.Second {
				mid := lo.Add((hi.Sub(lo) / 2).Truncate(time.Second))
				if _, o := mid.Zone(); o == prev {
					lo = mid
				} else {
					hi = mid
				}
			}
			name, off := hi.Zone()
			out = append(out, transition{at: hi, from: prev, to: off, name: name, dst: hi.IsDST()})
			prev = off
		}
		t = next
	}
	return out
}

// yearlyRule describes a transition that recurs on the nth (or last, n = -1)
// weekday of a month at a fixed wall-clock time.
type yearlyRule struct {
	kind    transition
	month   time.Month
	weekday time.Weekday
	n       int
	clock   time.Duration // since local midnight
}

func (r yearlyRule) in(year int) time.Time {
	var d time.Time
	if r.n > 0 {
		d = time.Date(year, r.month, 1, 0, 0, 0, 0, time.UTC)
		d = d.AddDate(0, 0, (int(r.weekday)-int(d.Weekday())+7)%7+7*(r.n-1))
	} else {
		d = time.Date(year, r.month+1, 0, 0, 0, 0, 0, time.UTC) // last day of month
		d = d.AddDate(0, 0, -((int(d.Weekday()) - int(r.weekday) + 7) % 7))
	}
	return d.Add(r.clock)
}

func (r yearlyRule) matches(tr transition) bool {
	w := tr.wall()
	got := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, time.UTC)
	return tr.sameKind(r.kind) && got.Equal(r.in(w.Year()))
}

var icsDays = [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

func (r yearlyRule) rrule() string {
	return fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=%d%s", int(r.month), r.n, icsDays[r.weekday])
}

// yearlyRules finds one rule per transition in the first year of trs that,
// together, predict every transition in trs. ok is false when the zone's
// changes don't follow such a pattern over the span (e.g. DST was abolished).
func yearlyRules(trs []transition) (rules []yearlyRule, ok bool) {
	first := trs[0].wall().Year()
	years := trs[len(trs)-1].wall().Year() - first + 1
	for _, tr := range trs {
		w := tr.wall()
		if w.Year() != first {
			break
		}
		base := yearlyRule{
			kind:    tr,
			month:   w.Month(),
			weekday: w.Weekday(),
			clock:   time.Duration(w.Hour())*time.Hour + time.Duration(w.Minute())*time.Minute + time.Duration(w.Second())*time.Second,
		}
		found := false
		for _, n := range []int{-1, (w.Day()-1)/7 + 1} {
			r := base
			r.n = n
			hits := 0
			for _, o := range trs {
				if r.matches(o) {
					hits++
				}
			}
			if hits == years {
				rules = append(rules, r)
				found = true
				break
			}
		}
		if !found {
			return nil, false
		}
	}
	// A lone change, or one change a year, is not a pattern: a zone that
	// made one permanent switch would otherwise flip offsets every year.
	if years < 2 || len(rules) < 2 {
		return nil, false
	}
	return rules, len(rules)*years == len(trs)
}

func formatOffset(sec int) string {
	sign := '+'
	if sec < 0 {
		sign, sec = '-', -sec
	}
	s := fmt.Sprintf("%c%02d%02d", sign, sec/3600, sec%3600/60)
	if sec%60 != 0 {
		s += fmt.Sprintf("%02d", sec%60)
	}
	return s
}

func writeObservance(sb *strings.Builder, tr transition, dtstart, rrule string) {
	kind := "STANDARD"
	if tr.dst {
		kind = "DAYLIGHT"
	}
	sb.WriteString("BEGIN:" + kind + "\r\n")
	sb.WriteString("DTSTART:" + dtstart + "\r\n")
	if rrule != "" {
		sb.WriteString("RRULE:" + rrule + "\r\n")
	}
	sb.WriteString("TZOFFSETFROM:" + formatOffset(tr.from) + "\r\n")
	sb.WriteString("TZOFFSETTO:" + formatOffset(tr.to) + "\r\n")
	if tr.name != "" && !strings.HasPrefix(tr.name, "+") && !strings.HasPrefix(tr.name, "-") {
		sb.WriteString("TZNAME:" + tr.name + "\r\n")
	}
	sb.WriteString("END:" + kind + "\r\n")
}

// vtimezone renders a VTIMEZONE for loc that covers events from earliest on.
// Clients such as Outlook need it to resolve a TZID; others use the IANA name.
// Yearly DST changes become RRULEs; irregular ones are listed up to ten years ahead.
func vtimezone(loc *time.Location, earliest, now time.Time) string {
	from := earliest.In(loc).Year() - 1
	to := max(now.Year(), from) + 10
	trs := transitions(loc, from, to)

	var sb strings.Builder
	sb.WriteString("BEGIN:VTIMEZONE\r\n")
	sb.WriteString("TZID:" + loc.String() + "\r\n")

	if len(trs) == 0 {
		name, off := time.Date(from, 1, 1, 0, 0, 0, 0, loc).Zone()
		writeObservance(&sb, transition{from: off, to: off, name: name}, "19700101T000000", "")
	} else {
		if trs[0].wall().Year() > from {
			// The zone's first change in range comes later: cover the time before it.
			name, _ := time.Date(from, 1, 1, 0, 0, 0, 0, loc).Zone()
			o := trs[0]
			writeObservance(&sb, transition{from: o.from, to: o.from, name: name, dst: !o.dst}, "19700101T000000", "")
		}
		if rules, ok := yearlyRules(trs); ok {
			for i, r := range rules {
				writeObservance(&sb, trs[i], trs[i].wall().Format("20060102T150405"), r.rrule())
			}
		} else {
			for _, tr := range trs {
				writeObservance(&sb, tr, tr.wall().Format("20060102T150405"), "")
			}
		}
	}

	sb.WriteString("END:VTIMEZONE\r\n")
	return sb.String()
}
