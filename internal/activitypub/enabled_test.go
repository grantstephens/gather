package activitypub

import (
	"net/http"
	"testing"

	"github.com/grantstephens/gather/internal/testutil"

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
	t.Parallel()
	prep := func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
		e.Router.BindFunc(GateMiddleware(app))
		ok := func(re *core.RequestEvent) error { return re.String(200, "reached") }
		e.Router.GET("/ap/actor", ok)
		e.Router.GET("/.well-known/webfinger", ok)
		e.Router.GET("/api/other", ok)
	}
	scenario := func(name, url string, enabled bool, status int, content string) {
		(&tests.ApiScenario{
			Name:            name,
			Method:          http.MethodGet,
			URL:             url,
			TestAppFactory:  gateApp(enabled),
			BeforeTestFunc:  prep,
			ExpectedStatus:  status,
			ExpectedContent: []string{content},
		}).Test(t)
	}
	for _, url := range []string{"/ap/actor", "/.well-known/webfinger"} {
		scenario("off hides "+url, url, false, 404, "not enabled")
		scenario("on serves "+url, url, true, 200, "reached")
	}
	scenario("other routes are untouched", "/api/other", false, 200, "reached")
}
