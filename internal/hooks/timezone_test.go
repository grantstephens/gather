package hooks_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grantstephens/gather/internal/hooks"
	"github.com/grantstephens/gather/internal/tz"
)

func TestSettingsCarryTheSiteTimeZone(t *testing.T) {
	s := newSite(t)
	zone, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	tz.Set(s.app, zone)
	hooks.RegisterTimeZoneHooks(s.app)

	if records, err := s.app.FindAllRecords("settings"); err != nil {
		t.Fatal(err)
	} else if len(records) == 0 {
		s.add("settings", map[string]any{"instance_name": "Test"})
	}

	code, body := s.do(http.MethodGet, "/api/collections/settings/records", "", "")
	if !strings.Contains(body, `"time_zone":"Europe/London"`) {
		t.Fatalf("no time zone on the public settings: %d %s", code, body)
	}
}
