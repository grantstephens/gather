package rss

import (
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

func TestFutureEventIsDatedWhenAddedAndTagFeedNamesItself(t *testing.T) {
	app := newTestApp(t)
	defer app.Cleanup()

	tags, err := app.FindCollectionByNameOrId("tags")
	if err != nil {
		t.Fatal(err)
	}
	tag := core.NewRecord(tags)
	tag.Set("name", "live music")
	tag.Set("status", "approved")
	if err := app.Save(tag); err != nil {
		t.Fatal(err)
	}
	ev := createTestEvent(t, app, "Gig", "", time.Now().AddDate(0, 1, 0), "")
	ev.Set("tags", []string{tag.Id})
	if err := app.Save(ev); err != nil {
		t.Fatal(err)
	}

	out, err := GenerateTagFeed(app, "https://example.com", tag)
	if err != nil {
		t.Fatal(err)
	}
	items := parseRSS(t, out).Channel.Items
	if want := ev.GetDateTime("created").Time().Format(time.RFC1123Z); len(items) != 1 || items[0].PubDate != want {
		t.Errorf("items = %+v, want one dated %q", items, want)
	}
	if want := `href="https://example.com/feed/tag/live%20music"`; !strings.Contains(string(out), want) {
		t.Errorf("missing self link %s", want)
	}
}
