package recurrence

import "testing"

func TestCheckTimezone(t *testing.T) {
	for _, tz := range []string{"UTC", "Europe/London", "America/Vancouver"} {
		if err := CheckTimezone(tz); err != nil {
			t.Errorf("CheckTimezone(%q) = %v, want nil", tz, err)
		}
	}
	for _, tz := range []string{"", "Not/AZone"} {
		if err := CheckTimezone(tz); err == nil {
			t.Errorf("CheckTimezone(%q) = nil, want error", tz)
		}
	}
}
