package seo

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/testutil"
)

func TestStripMarkdownKeepsContentAroundLabels(t *testing.T) {
	for in, want := range map[string]string{
		"Learn about open source: bring a laptop":  "Learn about open source: bring a laptop",
		"<p>Cost: £5</p><p>Join us on Friday</p>":  "Join us on Friday",
		"Join us<br>Booking: at the door":          "Join us",
		"Join us\n\n**Source:** https://a.example": "Join us",
	} {
		if got := stripMarkdown(in); got != want {
			t.Errorf("stripMarkdown(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOffersReadThousands(t *testing.T) {
	offer, ok := buildOffers("£1,200", "", "https://example.com").(Offer)
	if !ok || offer.Price != "1200" {
		t.Errorf("offer = %+v", offer)
	}
}

func TestTruncateTextKeepsCharactersWhole(t *testing.T) {
	if got := truncateText(strings.Repeat("音楽", 50), 160); !utf8.ValidString(got) {
		t.Errorf("invalid UTF-8: %q", got)
	}
}

func TestSiteCSPAllowsAnalyticsHost(t *testing.T) {
	col := core.NewBaseCollection("settings")
	rec := core.NewRecord(col)
	rec.Set("umami_src", "https://cdn.example/script.js")
	rec.Set("umami_host_url", "https://stats.example")
	csp := SiteCSP(rec)
	_, connect, _ := strings.Cut(csp, "connect-src ")
	connect, _, _ = strings.Cut(connect, ";")
	if !strings.Contains(connect, "https://stats.example") || strings.Count(csp, "https://stats.example") != 1 {
		t.Errorf("csp = %s", csp)
	}
}

func TestLLMsTxtLeavesOutMissingPages(t *testing.T) {
	got := BuildLLMsTxt("https://example.com", "Example", "", false, false)
	if strings.Contains(got, "/about") || strings.Contains(got, "/picks") {
		t.Errorf("links to pages that aren't there:\n%s", got)
	}
}

func TestRobotsAllowsImagesAndAdvertisedEndpoints(t *testing.T) {
	got := BuildRobotsTxt("https://example.com")
	for _, path := range []string{"/api/files/", "/api/search", "/api/events/expanded", "/api/places/nearby", "/feed.rss", "/feed.ics"} {
		if !strings.Contains(got, "Allow: "+path+"\n") {
			t.Errorf("%s is not allowed", path)
		}
	}
}

func TestPicksPagesShowPublishedEventsAtTheirNextDate(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()

	now := time.Now()
	weekly := saveEvent(t, app, "Weekly class", now.AddDate(-2, 0, 0), func(r *core.Record) {
		r.Set("recurrence_rule", "FREQ=DAILY")
	})
	draft := saveEvent(t, app, "Secret draft", now.AddDate(0, 0, 3), func(r *core.Record) {
		r.Set("status", "draft")
	})
	col, err := app.FindCollectionByNameOrId("picks")
	if err != nil {
		t.Fatal(err)
	}
	pick := core.NewRecord(col)
	pick.Set("title", "Weekend")
	pick.Set("slug", "weekend")
	pick.Set("start_date", "2027-01-08 00:00:00.000Z")
	pick.Set("events", []string{weekly.Id, draft.Id})
	if err := app.SaveNoValidate(pick); err != nil {
		t.Fatal(err)
	}

	page, err := GeneratePicksHTML(app, "weekend", "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(page), "Secret draft") {
		t.Error("draft event is on the picks page")
	}
	// The next daily date is today or tomorrow, never the first date.
	next := now.AddDate(0, 0, 1).Format("2 January")
	if !strings.Contains(string(page), next) && !strings.Contains(string(page), now.Format("2 January")) {
		t.Errorf("series not shown at its next date:\n%s", page)
	}

	index, err := GeneratePicksIndexHTML(app, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), "8 January 2027") {
		t.Error("picks index has no date")
	}

	// Only the draft is still to come, so it doesn't keep the post alive.
	old := saveEvent(t, app, "Old", now.AddDate(-1, 0, 0), nil)
	pick.Set("events", []string{old.Id, draft.Id})
	if got := PickLifecycle(app, pick, now); got != Retired {
		t.Errorf("PickLifecycle = %v, want Retired", got)
	}
}
