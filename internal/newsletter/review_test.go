package newsletter

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"

	"github.com/grantstephens/gather/internal/api"
	"github.com/grantstephens/gather/internal/seo"
)

func TestTickCatchesUpAndRetriesWhenNothingWasSent(t *testing.T) {
	f := newTickFixture(t)
	defer f.app.Cleanup()
	down := true
	f.app.OnMailerSend().BindFunc(func(e *core.MailerEvent) error {
		if down {
			return errors.New("smtp down")
		}
		return e.Next()
	})

	if sent, err := Tick(f.app, f.now, f.loc, testBase); err != nil || sent != 0 {
		t.Fatalf("Tick = %d, %v", sent, err)
	}
	if !f.pick(t).GetDateTime("newsletter_sent_at").IsZero() {
		t.Fatal("a send nobody received must not stay stamped")
	}
	down = false
	if sent, err := Tick(f.app, f.now.Add(30*time.Minute), f.loc, testBase); err != nil || sent != 2 {
		t.Errorf("late Tick = %d, %v; want 2", sent, err)
	}
}

func TestFailedConfirmationCanBeRequestedAgain(t *testing.T) {
	app := api.NewTestApp(t)
	defer app.Cleanup()
	enable(t, app)
	app.OnMailerSend().BindFunc(func(*core.MailerEvent) error { return errors.New("smtp down") })

	now := time.Now()
	pc, err := Subscribe(app, "a@example.com", "", testBase, now)
	if err != nil || pc == nil {
		t.Fatalf("Subscribe = %v, %v", pc, err)
	}
	if err := SendConfirmation(app, pc); err == nil {
		t.Fatal("expected the send to fail")
	}
	if pc, err := Subscribe(app, "a@example.com", "", testBase, now.Add(time.Minute)); err != nil || pc == nil {
		t.Errorf("retry = %v, %v; want another confirmation", pc, err)
	}
}

func TestSendTimeRequiredToEnable(t *testing.T) {
	app := api.NewTestApp(t)
	defer app.Cleanup()
	requireSendTime(app)
	setNewsletterSettings(t, app, false, nil)
	rec, err := app.FindFirstRecordByFilter("settings", "")
	if err != nil {
		t.Fatal(err)
	}
	rec.Set("newsletter_enabled", true)
	rec.Set("newsletter_send_time", "")
	if err := app.Save(rec); err == nil {
		t.Error("enabled without a send time")
	}
	rec.Set("newsletter_send_time", "09:00")
	if err := app.Save(rec); err != nil {
		t.Error(err)
	}
}

func TestEventWhenBeyondNinetyDaysAndPlainTextLinks(t *testing.T) {
	app := api.NewTestApp(t)
	defer app.Cleanup()
	now := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	id := mkEvent(t, app, time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC), time.Time{}, "published", "FREQ=YEARLY")
	ev, err := app.FindRecordById("events", id)
	if err != nil {
		t.Fatal(err)
	}
	want := seo.LongDateTime(time.Date(2027, 6, 15, 12, 0, 0, 0, time.UTC), time.UTC)
	if got := eventWhen(ev, now, time.UTC); got != want {
		t.Errorf("eventWhen = %q, want %q", got, want)
	}

	pick := mkPick(t, app, pickSpec{slug: "p", start: "2026-09-04"})
	pick.Set("blurb", "See [this](/event/x) and [that](//other.example/y).")
	_, _, text, _ := RenderCampaign(Campaign{Pick: pick, BaseURL: testBase, Now: now, Loc: time.UTC})
	if !strings.Contains(text, "[this]("+testBase+"/event/x)") || !strings.Contains(text, "[that](//other.example/y)") {
		t.Errorf("text = %s", text)
	}
}

func TestUnsubscribeReportsDatabaseFailure(t *testing.T) {
	(&tests.ApiScenario{
		Name: "unsubscribe when the delete fails", Method: http.MethodPost, URL: "/api/newsletter/unsubscribe?token=ut-u@example.com",
		TestAppFactory: factory, ExpectedStatus: 500, ExpectedContent: []string{"Something went wrong"},
		BeforeTestFunc: prep(func(t testing.TB, app *tests.TestApp) {
			seedSubscriber(t, app, "u@example.com", "confirmed", time.Now())
			app.OnRecordDelete().BindFunc(func(*core.RecordEvent) error { return errors.New("disk full") })
		}),
	}).Test(t)
}
