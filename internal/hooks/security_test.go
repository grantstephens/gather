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

const memberID = "member000000001"

// asMember runs a request as a freshly registered, non-staff user against the
// user and event hooks. check inspects the database afterwards.
func asMember(t *testing.T, name, method, url, body string, wantStatus int, want string, check func(testing.TB, *tests.TestApp)) {
	t.Helper()
	headers := map[string]string{"Content-Type": "application/json"}
	(&tests.ApiScenario{
		Name:    name,
		Method:  method,
		URL:     url,
		Body:    strings.NewReader(body),
		Headers: headers,
		TestAppFactory: func(t testing.TB) *tests.TestApp {
			app := api.NewTestApp(t)
			hooks.RegisterUserHooks(app)
			hooks.RegisterModerationHooks(app)
			hooks.RegisterRecurrenceHooks(app)
			users, err := app.FindCollectionByNameOrId("users")
			if err != nil {
				t.Fatal(err)
			}
			rec := core.NewRecord(users)
			rec.Id = memberID
			rec.SetEmail("member@example.com")
			rec.SetPassword("password123456")
			rec.Set("role", "user")
			if err := app.Save(rec); err != nil {
				t.Fatal(err)
			}
			token, err := rec.NewStaticAuthToken(0)
			if err != nil {
				t.Fatal(err)
			}
			headers["Authorization"] = token
			events, err := app.FindCollectionByNameOrId("events")
			if err != nil {
				t.Fatal(err)
			}
			ev := core.NewRecord(events)
			ev.Id = "ownedevent00001"
			ev.Set("title", "Mine")
			ev.Set("start_datetime", "2027-03-01 19:00:00.000Z")
			ev.Set("status", "pending")
			ev.Set("author", memberID)
			ev.Set("slug", "mine")
			if err := app.Save(ev); err != nil {
				t.Fatal(err)
			}
			return app
		},
		ExpectedStatus:  wantStatus,
		ExpectedContent: []string{want},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, _ *http.Response) {
			check(t, app)
		},
	}).Test(t)
}

func field(collection, id, name, want string) func(testing.TB, *tests.TestApp) {
	return func(t testing.TB, app *tests.TestApp) {
		rec, err := app.FindRecordById(collection, id)
		if err != nil {
			t.Fatal(err)
		}
		if got := rec.GetString(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestMemberCannotChangeOwnRole(t *testing.T) {
	url := "/api/collections/users/records/" + memberID
	for _, role := range []string{"admin", "editor"} {
		asMember(t, "promote to "+role, http.MethodPatch, url, `{"role":"`+role+`"}`,
			http.StatusForbidden, `"status":403`, field("users", memberID, "role", "user"))
	}
	asMember(t, "other profile fields still save", http.MethodPatch, url, `{"display_name":"Sam","role":"user"}`,
		http.StatusOK, `"display_name":"Sam"`, field("users", memberID, "display_name", "Sam"))
}

func TestMemberCannotChooseEventAuthorOrSlug(t *testing.T) {
	asMember(t, "create", http.MethodPost, "/api/collections/events/records",
		`{"title":"Ceilidh","start_datetime":"2027-03-01 19:00:00.000Z","status":"pending","author":"","slug":"mine-too"}`,
		http.StatusOK, `"title":"Ceilidh"`, func(t testing.TB, app *tests.TestApp) {
			rec, err := app.FindFirstRecordByFilter("events", "title = 'Ceilidh'")
			if err != nil {
				t.Fatal(err)
			}
			if rec.GetString("author") != memberID || rec.GetString("slug") == "mine-too" {
				t.Errorf("author = %q, slug = %q", rec.GetString("author"), rec.GetString("slug"))
			}
		})
	url := "/api/collections/events/records/ownedevent00001"
	asMember(t, "update slug", http.MethodPatch, url, `{"slug":"town-hall"}`,
		http.StatusOK, `"slug":"mine"`, field("events", "ownedevent00001", "slug", "mine"))
	asMember(t, "update author", http.MethodPatch, url, `{"author":""}`,
		http.StatusOK, `"title":"Mine"`, field("events", "ownedevent00001", "author", memberID))
}

func TestRecurrenceRuleIsValidated(t *testing.T) {
	const create = "/api/collections/events/records"
	body := func(rule string) string {
		return `{"title":"Ceilidh","start_datetime":"2027-03-01 19:00:00.000Z","status":"pending","recurrence_rule":"` + rule + `"}`
	}
	none := func(t testing.TB, app *tests.TestApp) {
		if _, err := app.FindFirstRecordByFilter("events", "title = 'Ceilidh'"); err == nil {
			t.Error("event with a rejected rule was saved")
		}
	}
	for _, rule := range []string{"FREQ=SECONDLY", "FREQ=DAILY;BYHOUR=1,2,3", "not a rule"} {
		asMember(t, rule, http.MethodPost, create, body(rule), http.StatusBadRequest, "recurrence_rule", none)
	}
	asMember(t, "weekly", http.MethodPost, create, body("FREQ=WEEKLY;COUNT=3"),
		http.StatusOK, `"recurrence_rule":"FREQ=WEEKLY;COUNT=3"`, func(testing.TB, *tests.TestApp) {})
}
