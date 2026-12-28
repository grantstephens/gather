package rss

import (
	"encoding/xml"
	"fmt"
	"net/url"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/recurrence"
)

type RSS struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	AtomNS  string   `xml:"xmlns:atom,attr"`
	Channel Channel  `xml:"channel"`
}

type Channel struct {
	Title         string   `xml:"title"`
	Link          string   `xml:"link"`
	Description   string   `xml:"description"`
	Language      string   `xml:"language"`
	LastBuildDate string   `xml:"lastBuildDate"`
	AtomLink      AtomLink `xml:"atom:link"`
	Items         []Item   `xml:"item"`
}

type AtomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type Item struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description,omitempty"`
	PubDate     string `xml:"pubDate"`
	GUID        string `xml:"guid"`
}

func eventURL(baseURL string, event *core.Record) string {
	if slug := event.GetString("slug"); slug != "" {
		return fmt.Sprintf("%s/event/%s", baseURL, slug)
	}
	return fmt.Sprintf("%s/event/%s", baseURL, event.Id)
}

// GenerateTagFeed is the feed of the events with one tag.
func GenerateTagFeed(app core.App, baseURL string, tag *core.Record) ([]byte, error) {
	return generate(app, baseURL, "/feed/tag/"+url.PathEscape(tag.GetString("name")), "tags.id ?= '"+tag.Id+"'")
}

// GenerateFeed is the site's feed, at /feed.rss.
func GenerateFeed(app core.App, baseURL string, filter string) ([]byte, error) {
	return generate(app, baseURL, "/feed.rss", filter)
}

func generate(app core.App, baseURL, selfPath, filter string) ([]byte, error) {
	// Get settings
	settings, _ := app.FindFirstRecordByFilter("settings", "id != ''")

	instanceName := "Gather"
	instanceDesc := "Community Events"
	if settings != nil {
		if name := settings.GetString("instance_name"); name != "" {
			instanceName = name
		}
		if desc := settings.GetString("instance_description"); desc != "" {
			instanceDesc = desc
		}
	}

	listed, err := recurrence.Listing(app, time.Now(), filter, nil, 50)
	if err != nil {
		return nil, err
	}

	// Build items
	items := make([]Item, 0, len(listed))
	for _, o := range listed {
		event := o.Record
		// The series' own start, not its next date: feed readers may hide an item
		// dated in the future, and a series would then stay hidden.
		pubDate := event.GetDateTime("start_datetime").Time()
		// A date still to come has the same problem, so it gives way to the
		// date the event was added.
		if pubDate.IsZero() || pubDate.After(time.Now()) {
			pubDate = event.GetDateTime("created").Time()
		}
		url := eventURL(baseURL, event)
		desc := event.GetString("description")
		if rule := event.GetString("recurrence_rule"); rule != "" {
			label := recurrence.HumanLabel(rule)
			desc = label + "\n\n" + desc
		}
		items = append(items, Item{
			Title:       event.GetString("title"),
			Link:        url,
			Description: desc,
			PubDate:     pubDate.Format(time.RFC1123Z),
			GUID:        url,
		})
	}

	feedURL := baseURL + selfPath
	rss := RSS{
		Version: "2.0",
		AtomNS:  "http://www.w3.org/2005/Atom",
		Channel: Channel{
			Title:         instanceName,
			Link:          baseURL,
			Description:   instanceDesc,
			Language:      "en",
			LastBuildDate: time.Now().UTC().Format(time.RFC1123Z),
			AtomLink: AtomLink{
				Href: feedURL,
				Rel:  "self",
				Type: "application/rss+xml",
			},
			Items: items,
		},
	}

	output, err := xml.MarshalIndent(rss, "", "  ")
	if err != nil {
		return nil, err
	}

	return append([]byte(xml.Header), output...), nil
}
