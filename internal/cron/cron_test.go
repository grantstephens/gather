package cron_test

import (
	"os"
	"testing"
	"time"

	dbx "github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/cron"
	"github.com/grantstephens/gather/internal/testutil"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Cleanup()
	os.Exit(code)
}

func save(t *testing.T, app core.App, collection string, fields map[string]any) *core.Record {
	t.Helper()
	col, err := app.FindCollectionByNameOrId(collection)
	if err != nil {
		t.Fatal(err)
	}
	r := core.NewRecord(col)
	r.Load(fields)
	if err := app.SaveNoValidate(r); err != nil {
		t.Fatal(err)
	}
	return r
}

func run(t *testing.T, app core.App, id string) {
	t.Helper()
	for _, job := range app.Cron().Jobs() {
		if job.Id() == id {
			job.Run()
			return
		}
	}
	t.Fatalf("no job %q", id)
}

func TestStalePendingCleanupGoesByLastUpdate(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	save(t, app, "settings", map[string]any{"instance_name": "Test", "moderation_enabled": true})
	old := time.Now().AddDate(0, 0, -100).UTC().Format("2006-01-02 15:04:05.000Z")
	event := func(columns dbx.Params) string {
		e := save(t, app, "events", map[string]any{"title": "Quiz", "status": "pending", "start_datetime": time.Now()})
		if _, err := app.DB().Update("events", columns, dbx.HashExp{"id": e.Id}).Execute(); err != nil {
			t.Fatal(err)
		}
		return e.Id
	}
	resubmitted := event(dbx.Params{"created": old})
	stale := event(dbx.Params{"created": old, "updated": old})

	cron.Register(app, "https://example.test")
	run(t, app, "stale-pending-cleanup")

	for id, want := range map[string]string{resubmitted: "pending", stale: "cancelled"} {
		e, err := app.FindRecordById("events", id)
		if err != nil {
			t.Fatal(err)
		}
		if got := e.GetString("status"); got != want {
			t.Errorf("status = %q, want %q", got, want)
		}
	}
}

func TestPicksAreNotAnnouncedWhenSwitchedOff(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	settings := save(t, app, "settings", map[string]any{"instance_name": "Test", "ap_enabled": true})
	now := time.Now().UTC()
	saturday := now.AddDate(0, 0, (6-int(now.Weekday())+7)%7)
	pick := save(t, app, "picks", map[string]any{"title": "Picks", "slug": "picks", "start_date": saturday.Format("2006-01-02") + " 12:00:00.000Z"})
	cron.Register(app, "https://example.test")
	announced := func() bool {
		p, err := app.FindRecordById("picks", pick.Id)
		if err != nil {
			t.Fatal(err)
		}
		return p.GetBool("ap_announced")
	}

	run(t, app, "picks-ap-announcement")
	if announced() {
		t.Fatal("announced with weekend picks switched off")
	}
	settings.Set("weekend_picks_enabled", true)
	if err := app.Save(settings); err != nil {
		t.Fatal(err)
	}
	run(t, app, "picks-ap-announcement")
	if !announced() {
		t.Error("not announced with weekend picks switched on")
	}
}
