package seo

import (
	"fmt"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/testutil"
)

func BenchmarkGenerateSitemap(b *testing.B) {
	app, err := testutil.NewApp()
	if err != nil {
		b.Fatal(err)
	}
	defer app.Cleanup()
	add := func(collection string, fields map[string]any) string {
		col, err := app.FindCollectionByNameOrId(collection)
		if err != nil {
			b.Fatal(err)
		}
		r := core.NewRecord(col)
		r.Load(fields)
		if err := app.Save(r); err != nil {
			b.Fatal(err)
		}
		return r.Id
	}
	var places, tags []string
	for n := range 30 {
		places = append(places, add("places", map[string]any{"name": fmt.Sprintf("Hall %d", n), "city": "Perth", "status": "approved"}))
	}
	for n := range 10 {
		tags = append(tags, add("tags", map[string]any{"name": fmt.Sprintf("tag%d", n), "status": "approved"}))
	}
	start := time.Now().UTC().Truncate(time.Hour)
	for n := range 300 {
		rule := ""
		if n%10 == 0 {
			rule = "FREQ=WEEKLY"
		}
		add("events", map[string]any{
			"title": fmt.Sprintf("Event %d", n), "description": "A friendly community evening.", "status": "published",
			"start_datetime": start.Add(time.Duration(n) * 7 * time.Hour), "recurrence_rule": rule,
			"place": places[n%30], "tags": []string{tags[n%10]},
		})
	}
	for b.Loop() {
		if _, err := GenerateSitemap(app, "https://example.com"); err != nil {
			b.Fatal(err)
		}
	}
}
