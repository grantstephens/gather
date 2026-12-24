package seo

import (
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/testutil"
)

// A place or tag page exists only while it has an upcoming event, so the
// sitemap must not list the others, even when a recently ended event is listed.
func TestSitemapListsOnlyPlacesAndTagsWithUpcomingEvents(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	add := func(collection string, fields map[string]any) string {
		col, err := app.FindCollectionByNameOrId(collection)
		if err != nil {
			t.Fatal(err)
		}
		r := core.NewRecord(col)
		r.Load(fields)
		if err := app.Save(r); err != nil {
			t.Fatal(err)
		}
		return r.Id
	}
	for name, start := range map[string]time.Time{
		"soon": time.Now().Add(48 * time.Hour),
		"gone": time.Now().Add(-48 * time.Hour),
	} {
		place := add("places", map[string]any{"name": name, "slug": name + "-hall", "status": "approved"})
		tag := add("tags", map[string]any{"name": name + "-tag", "status": "approved"})
		add("events", map[string]any{
			"title": name, "slug": name + "-event", "status": "published",
			"start_datetime": start.UTC(), "place": place, "tags": []string{tag},
		})
	}

	raw, err := GenerateSitemap(app, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	xml := string(raw)
	for _, want := range []string{"/event/soon-event<", "/event/gone-event<", "/place/soon-hall<", "/tag/soon-tag<"} {
		if !strings.Contains(xml, want) {
			t.Errorf("missing %s in %s", want, xml)
		}
	}
	for _, unwanted := range []string{"/place/gone-hall<", "/tag/gone-tag<"} {
		if strings.Contains(xml, unwanted) {
			t.Errorf("listed %s", unwanted)
		}
	}
}
