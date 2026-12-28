package textutil_test

import (
	"os"
	"testing"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/testutil"
	"github.com/grantstephens/gather/internal/textutil"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Cleanup()
	os.Exit(code)
}

func TestDecodeAllExistingCoversPlacesAndTags(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()

	save := func(collection, name string) string {
		col, err := app.FindCollectionByNameOrId(collection)
		if err != nil {
			t.Fatal(err)
		}
		r := core.NewRecord(col)
		r.Set("name", name)
		r.Set("status", "approved")
		if err := app.SaveNoValidate(r); err != nil {
			t.Fatal(err)
		}
		return r.Id
	}
	place := save("places", "Potter&#039;s")
	tag := save("tags", "Food &amp; Drink")
	save("tags", "Arts & Crafts")
	clash := save("tags", "Arts &amp; Crafts")

	if err := textutil.DecodeAllExisting(app); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ collection, id, want string }{
		{"places", place, "Potter's"},
		{"tags", tag, "Food & Drink"},
		{"tags", clash, "Arts &amp; Crafts"}, // the name is taken
	} {
		r, err := app.FindRecordById(c.collection, c.id)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.GetString("name"); got != c.want {
			t.Errorf("%s name = %q, want %q", c.collection, got, c.want)
		}
	}
}
