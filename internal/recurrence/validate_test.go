package recurrence

import (
	"testing"
	"time"
)

func TestExpandRejectsSubDailyRules(t *testing.T) {
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, rule := range []string{
		"FREQ=SECONDLY", "FREQ=MINUTELY", "FREQ=HOURLY",
		"FREQ=DAILY;BYHOUR=1,2", "FREQ=DAILY;BYMINUTE=1,2", "FREQ=DAILY;BYSECOND=1,2",
	} {
		if _, err := Expand(rule, start, start, start.AddDate(0, 0, 1), time.UTC); err == nil {
			t.Errorf("%s: expanded", rule)
		}
	}
}
