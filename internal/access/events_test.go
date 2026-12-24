package access_test

import (
	"os"
	"testing"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/access"
	"github.com/grantstephens/gather/internal/testutil"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Cleanup()
	os.Exit(code)
}

func TestEventFollowsViewRule(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	add := func(collection string, fields map[string]any) *core.Record {
		col, err := app.FindCollectionByNameOrId(collection)
		if err != nil {
			t.Fatal(err)
		}
		r := core.NewRecord(col)
		r.Load(fields)
		if col.IsAuth() {
			r.SetPassword("password12345")
		}
		if err := app.Save(r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	callers := map[string]*core.Record{"guest": nil}
	for _, role := range []string{"user", "editor", "admin"} {
		callers[role] = add("users", map[string]any{"email": role + "@example.test", "role": role})
	}

	for _, status := range []string{"published", "pending", "draft", "cancelled"} {
		id := add("events", map[string]any{"title": status, "status": status, "start_datetime": "2027-01-01 10:00:00.000Z"}).Id
		for name, auth := range callers {
			want := status == "published" || name == "editor" || name == "admin"
			record, err := access.Event(app, &core.RequestInfo{Auth: auth}, id)
			if got := err == nil && record != nil; got != want {
				t.Errorf("%s viewing %s: visible = %v, want %v (%v)", name, status, got, want, err)
			}
		}
	}
}
