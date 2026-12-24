package hooks_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/grantstephens/gather/internal/api"
	"github.com/grantstephens/gather/internal/hooks"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
)

const eventBody = `{"title":"Open mic","description":"x","start_datetime":"2027-03-01 19:00:00.000Z","status":"%s"}`

// flagApp returns a factory for a test app with the moderation hooks and a
// settings record carrying the given flags.
func flagApp(anonymous, moderated bool) func(testing.TB) *tests.TestApp {
	return func(t testing.TB) *tests.TestApp {
		app := api.NewTestApp(t)
		hooks.RegisterModerationHooks(app)
		col, err := app.FindCollectionByNameOrId("settings")
		if err != nil {
			t.Fatal(err)
		}
		rec := core.NewRecord(col)
		rec.Set("anonymous_submissions_enabled", anonymous)
		rec.Set("moderation_enabled", moderated)
		if err := app.Save(rec); err != nil {
			t.Fatal(err)
		}
		return app
	}
}

func submit(t *testing.T, name string, anonymous, moderated bool, requested string, wantStatus int, wantEvent string) {
	t.Helper()
	content := `"title":"Open mic"`
	if wantStatus == http.StatusForbidden {
		content = "Anonymous submissions are turned off"
	}
	(&tests.ApiScenario{
		Name:            name,
		Method:          http.MethodPost,
		URL:             "/api/collections/events/records",
		Body:            strings.NewReader(strings.Replace(eventBody, "%s", requested, 1)),
		Headers:         map[string]string{"Content-Type": "application/json"},
		TestAppFactory:  flagApp(anonymous, moderated),
		ExpectedStatus:  wantStatus,
		ExpectedContent: []string{content},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, _ *http.Response) {
			rec, err := app.FindFirstRecordByFilter("events", "")
			if wantEvent == "" {
				if err == nil {
					t.Errorf("an event was created with status %q", rec.GetString("status"))
				}
				return
			}
			if err != nil {
				t.Fatalf("no event created: %v", err)
			}
			if got := rec.GetString("status"); got != wantEvent {
				t.Errorf("status = %q, want %q", got, wantEvent)
			}
		},
	}).Test(t)
}

func TestAnonymousSubmissionsFlag(t *testing.T) {
	submit(t, "off blocks anonymous creates", false, true, "pending", http.StatusForbidden, "")
	submit(t, "on lets them through, held for review", true, true, "pending", http.StatusOK, "pending")
}

func TestModerationFlag(t *testing.T) {
	submit(t, "on: a requested publish is held", true, true, "published", http.StatusOK, "pending")
	submit(t, "off: a pending submission goes live", true, false, "pending", http.StatusOK, "published")
	submit(t, "off: drafts stay drafts", true, false, "draft", http.StatusOK, "draft")
	submit(t, "off: cancelled is still refused", true, false, "cancelled", http.StatusOK, "pending")
}
