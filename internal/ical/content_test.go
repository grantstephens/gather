package ical

import (
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

func TestSingleEventContent(t *testing.T) {
	app := newTestApp(t)
	defer app.Cleanup()

	places, err := app.FindCollectionByNameOrId("places")
	if err != nil {
		t.Fatal(err)
	}
	place := core.NewRecord(places)
	place.Set("name", "Town Hall")
	place.Set("city", "Perth")
	place.Set("status", "approved")
	if err := app.Save(place); err != nil {
		t.Fatal(err)
	}

	start := time.Date(2027, 3, 2, 19, 0, 0, 0, time.UTC)
	ev := createTestEvent(t, app, "Quiz", "<p>Doors 7pm</p><p>Kids <5 free. Bring a torch</p>", start, start.Add(-time.Hour))
	ev.Set("place", place.Id)
	ev.Set("recurrence_rule", "RRULE:FREQ=WEEKLY")
	ev.Set("updated", "2027-02-01 12:00:00.000Z")
	if err := app.SaveNoValidate(ev); err != nil {
		t.Fatal(err)
	}
	saved, err := app.FindRecordById("events", ev.Id)
	if err != nil {
		t.Fatal(err)
	}

	out, err := GenerateSingleEvent(app, "https://example.com", ev.Id)
	if err != nil {
		t.Fatal(err)
	}
	got := unfold(string(out))
	for _, want := range []string{
		"\r\nRRULE:FREQ=WEEKLY\r\n",
		"LOCATION:Town Hall\\, Perth\r\n",
		"DESCRIPTION:Doors 7pm\\nKids <5 free. Bring a torch\r\n",
		"DTSTAMP:" + formatICSTime(saved.GetDateTime("updated").Time()),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "DTEND") {
		t.Errorf("an end before the start must be left out:\n%s", got)
	}
}
