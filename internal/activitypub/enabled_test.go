package activitypub

import (
	"net/http"
	"testing"

	"gather/internal/testutil"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
)

func gateApp(enabled bool) func(testing.TB) *tests.TestApp {
	return func(t testing.TB) *tests.TestApp {
		app, err := testutil.NewApp()
		if err != nil {
			t.Fatal(err)
		}
		col, _ := app.FindCollectionByNameOrId("settings")
		s := core.NewRecord(col)
		s.Set("ap_enabled", enabled)
		if err := app.Save(s); err != nil {
			t.Fatal(err)
		}
		return app
	}
}

func TestGateMiddleware(t *testing.T) {
	prep := func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
		e.Router.BindFunc(GateMiddleware(app))
		ok := func(re *core.RequestEvent) error { return re.String(200, "reached") }
		e.Router.GET("/ap/actor", ok)
		e.Router.GET("/.well-known/webfinger", ok)
		e.Router.GET("/api/other", ok)
	}
	for _, url := range []string{"/ap/actor", "/.well-known/webfinger"} {
		(&tests.ApiScenario{Name: "off hides " + url, Method: http.MethodGet, URL: url, TestAppFactory: gateApp(false),
			BeforeTestFunc: prep, ExpectedStatus: 404, ExpectedContent: []string{"not enabled"}}).Test(t)
		(&tests.ApiScenario{Name: "on serves " + url, Method: http.MethodGet, URL: url, TestAppFactory: gateApp(true),
			BeforeTestFunc: prep, ExpectedStatus: 200, ExpectedContent: []string{"reached"}}).Test(t)
	}
	(&tests.ApiScenario{Name: "other routes are untouched", Method: http.MethodGet, URL: "/api/other", TestAppFactory: gateApp(false),
		BeforeTestFunc: prep, ExpectedStatus: 200, ExpectedContent: []string{"reached"}}).Test(t)
}
