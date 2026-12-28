package hooks_test

import (
	"testing"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/api"
	"github.com/grantstephens/gather/internal/hooks"
)

func TestRecurrenceHookStripsPrefixAndRefusesDTSTART(t *testing.T) {
	app := api.NewTestApp(t)
	defer app.Cleanup()
	hooks.RegisterRecurrenceHooks(app)

	col, err := app.FindCollectionByNameOrId("events")
	if err != nil {
		t.Fatal(err)
	}
	ev := core.NewRecord(col)
	ev.Set("title", "Weekly")
	ev.Set("description", "Weekly")
	ev.Set("status", "published")
	ev.Set("start_datetime", "2027-03-02 10:00:00.000Z")
	ev.Set("recurrence_rule", "RRULE:FREQ=WEEKLY;BYDAY=TU")
	if err := app.Save(ev); err != nil {
		t.Fatal(err)
	}
	if got := ev.GetString("recurrence_rule"); got != "FREQ=WEEKLY;BYDAY=TU" {
		t.Errorf("stored rule = %q", got)
	}
	ev.Set("recurrence_rule", "DTSTART:20270302T100000Z\nRRULE:FREQ=WEEKLY")
	if err := app.Save(ev); err == nil {
		t.Error("a DTSTART line was accepted")
	}
}
