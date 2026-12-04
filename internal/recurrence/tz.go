package recurrence

import (
	"fmt"
	"time"
)

// CheckTimezone returns an error unless tz (the TZ environment variable) names
// a zone Go can load. Recurring events repeat on local dates, so the server
// must know which zone that is: Go silently falls back to UTC for an empty or
// unknown TZ, which would put every occurrence on the wrong day.
func CheckTimezone(tz string) error {
	if tz == "" {
		return fmt.Errorf("TZ is not set: set it to the IANA zone your events happen in (e.g. Europe/London, or UTC)")
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("TZ=%q is not a valid timezone: %w", tz, err)
	}
	return nil
}
