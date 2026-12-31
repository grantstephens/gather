package hooks_test

import (
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/hooks"
	"github.com/grantstephens/gather/internal/testutil"
	"github.com/grantstephens/gather/internal/tz"
)

func TestModeratorAlertShowsTheLocalStartTime(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	tz.Set(app, london)
	hooks.RegisterEventHooks(app, "https://example.com")

	users, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		t.Fatal(err)
	}
	admin := core.NewRecord(users)
	admin.SetEmail("admin@example.com")
	admin.SetPassword("password1234567")
	admin.Set("role", "admin")
	if err := app.Save(admin); err != nil {
		t.Fatal(err)
	}

	saveEventAt(t, app, "pending", time.Date(2027, 6, 15, 18, 0, 0, 0, time.UTC))

	if app.TestMailer.TotalSend() != 1 {
		t.Fatalf("sent %d mails, want 1", app.TestMailer.TotalSend())
	}
	want := "Tuesday, June 15, 2027 at 7:00 PM BST"
	if text := app.TestMailer.LastMessage().Text; !strings.Contains(text, want) {
		t.Errorf("mail does not give the start as %q:\n%s", want, text)
	}

	// A flood of submissions stops at the daily limit, and the last alert says so.
	const limit = 20
	for range limit + 5 {
		saveEventAt(t, app, "pending", time.Date(2027, 6, 15, 18, 0, 0, 0, time.UTC))
	}
	if n := app.TestMailer.TotalSend(); n != limit {
		t.Errorf("sent %d alerts, want %d", n, limit)
	}
	if m := app.TestMailer.LastMessage(); !strings.Contains(m.Text, "daily limit") || !strings.Contains(m.HTML, "daily limit") {
		t.Errorf("the last alert does not mention the limit:\n%s", m.Text)
	}
}
