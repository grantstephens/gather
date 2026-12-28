package seo

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grantstephens/gather/internal/tz"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

// EventJSONLD represents a Schema.org Event in JSON-LD format
type EventJSONLD struct {
	Context             string          `json:"@context"`
	Type                string          `json:"@type"`
	Name                string          `json:"name"`
	Description         string          `json:"description,omitempty"`
	StartDate           string          `json:"startDate"`
	EndDate             string          `json:"endDate,omitempty"`
	EventStatus         string          `json:"eventStatus"`
	EventAttendanceMode string          `json:"eventAttendanceMode"`
	Location            *EventLocation  `json:"location,omitempty"`
	Image               string          `json:"image,omitempty"`
	Organizer           *EventOrganizer `json:"organizer,omitempty"`
	Offers              any             `json:"offers,omitempty"`
	URL                 string          `json:"url"`
}

// EventLocation represents a Schema.org Place for event location
type EventLocation struct {
	Type    string        `json:"@type"`
	Name    string        `json:"name"`
	Address *EventAddress `json:"address,omitempty"`
	Geo     *EventGeo     `json:"geo,omitempty"`
}

// EventAddress represents a Schema.org PostalAddress
type EventAddress struct {
	Type            string `json:"@type"`
	StreetAddress   string `json:"streetAddress,omitempty"`
	AddressLocality string `json:"addressLocality,omitempty"`
	AddressCountry  string `json:"addressCountry,omitempty"`
}

// EventGeo represents Schema.org GeoCoordinates
type EventGeo struct {
	Type      string  `json:"@type"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// EventOrganizer represents a Schema.org Organization
type EventOrganizer struct {
	Type string `json:"@type"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// GenerateEventJSONLD creates Schema.org Event JSON-LD from a PocketBase event record
func GenerateEventJSONLD(app core.App, event *core.Record, baseURL string) ([]byte, error) {
	placeName, placeCity := "", ""
	if placeID := event.GetString("place"); placeID != "" {
		if p, err := app.FindRecordById("places", placeID); err == nil {
			placeName, placeCity = p.GetString("name"), p.GetString("city")
		}
	}

	jsonLD := &EventJSONLD{
		Context:             "https://schema.org",
		Type:                "Event",
		Name:                event.GetString("title"),
		Description:         metaDescription(event.GetString("description"), event.GetDateTime("start_datetime").Time(), placeName, placeCity, tz.Of(app)),
		StartDate:           formatDateTime(event.GetDateTime("start_datetime"), tz.Of(app)),
		EventStatus:         mapEventStatus(event.GetString("status")),
		EventAttendanceMode: determineAttendanceMode(event),
		URL:                 eventPageURL(baseURL, event),
	}

	if o := buildOffers(event.GetString("cost"), event.GetString("source_url"), jsonLD.URL); o != nil {
		jsonLD.Offers = o
	}

	// Use the stored end only if it is after the start, otherwise assume two
	// hours. An earlier end is a typo or bad import and fails Google's checks.
	start := event.GetDateTime("start_datetime")
	if end := event.GetDateTime("end_datetime"); !end.IsZero() && end.Time().After(start.Time()) {
		jsonLD.EndDate = formatDateTime(end, tz.Of(app))
	} else if !start.IsZero() {
		jsonLD.EndDate = start.Time().Add(2 * time.Hour).In(tz.Of(app)).Format(time.RFC3339)
	}

	// Add location if place exists
	if placeID := event.GetString("place"); placeID != "" {
		place, err := app.FindRecordById("places", placeID)
		if err == nil {
			loc := place.GetGeoPoint("location")
			jsonLD.Location = &EventLocation{
				Type: "Place",
				Name: place.GetString("name"),
			}
			if loc.Lat != 0 || loc.Lon != 0 {
				jsonLD.Location.Geo = &EventGeo{
					Type:      "GeoCoordinates",
					Latitude:  loc.Lat,
					Longitude: loc.Lon,
				}
			}

			// Add address if available
			if address := place.GetString("address"); address != "" {
				jsonLD.Location.Address = &EventAddress{
					Type:            "PostalAddress",
					StreetAddress:   address,
					AddressLocality: place.GetString("city"),
					AddressCountry:  place.GetString("country_code"),
				}
			}
		}
	}

	// Add image if exists
	if image := event.GetString("image"); image != "" {
		jsonLD.Image = fmt.Sprintf("%s/api/files/events/%s/%s", baseURL, event.Id, image)
	}

	// Add organizer from settings
	settings, err := app.FindFirstRecordByFilter("settings", "")
	if err == nil {
		if instanceName := settings.GetString("instance_name"); instanceName != "" {
			jsonLD.Organizer = &EventOrganizer{
				Type: "Organization",
				Name: instanceName,
				URL:  baseURL,
			}
		}
	}

	return json.MarshalIndent(jsonLD, "", "  ")
}

// formatDateTime converts types.DateTime to ISO 8601 (RFC3339) format in loc.
// Using the event zone ensures BST events show +01:00 rather than UTC Z, which Google
// uses to display the correct local time to users.
func formatDateTime(t types.DateTime, loc *time.Location) string {
	if t.IsZero() {
		return ""
	}
	return t.Time().In(loc).Format(time.RFC3339)
}

// mapEventStatus converts event status to Schema.org EventStatusType
func mapEventStatus(status string) string {
	switch status {
	case "cancelled":
		return "https://schema.org/EventCancelled"
	case "published":
		return "https://schema.org/EventScheduled"
	default:
		return "https://schema.org/EventScheduled"
	}
}

// determineAttendanceMode checks if event is online or offline
func determineAttendanceMode(event *core.Record) string {
	// If event has a physical place, it's offline
	if placeID := event.GetString("place"); placeID != "" {
		return "https://schema.org/OfflineEventAttendanceMode"
	}
	// If event has online_locations, it's online
	if onlineLocations := event.GetString("online_locations"); onlineLocations != "" && onlineLocations != "[]" && onlineLocations != "null" {
		return "https://schema.org/OnlineEventAttendanceMode"
	}
	// Default to offline
	return "https://schema.org/OfflineEventAttendanceMode"
}

// stripMarkdown removes markdown, HTML, and scraper boilerplate from text
func stripMarkdown(text string) string {
	// HTML blocks are lines of their own while the labels below are matched.
	// The mark turns those breaks back into spaces afterwards.
	text = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|li|ul|ol|h[1-6]|blockquote)>`).ReplaceAllString(text, "\n\u2028")
	// Remove HTML tags
	text = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(text, " ")
	// Remove scraper-appended boilerplate lines (Cost/Booking/Source). Only a
	// line starting with the label: "open source: ..." mid-sentence is content.
	text = regexp.MustCompile(`(?im)^[ \t*_\x{2028}]*(Cost|Booking|Source)[ \t*_]*:.*`).ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\n\u2028", " ")
	// Remove markdown links [text](url)
	text = regexp.MustCompile(`\[([^\]]+)\]\([^\)]+\)`).ReplaceAllString(text, "$1")
	// Remove bare URLs
	text = regexp.MustCompile(`https?://\S+`).ReplaceAllString(text, "")
	// Remove bold/italic **text** or *text*
	text = regexp.MustCompile(`\*\*([^\*]+)\*\*`).ReplaceAllString(text, "$1")
	text = regexp.MustCompile(`\*([^\*]+)\*`).ReplaceAllString(text, "$1")
	// Remove headings
	text = regexp.MustCompile(`(?m)^#+\s+`).ReplaceAllString(text, "")
	// Remove list markers
	text = regexp.MustCompile(`(?m)^[\*\-\+]\s+`).ReplaceAllString(text, "")
	text = regexp.MustCompile(`(?m)^\d+\.\s+`).ReplaceAllString(text, "")
	// Collapse multiple spaces/newlines
	text = regexp.MustCompile(`[ \t]+`).ReplaceAllString(text, " ")
	text = regexp.MustCompile(` ?\n\s*`).ReplaceAllString(text, "\n")
	// Trim whitespace
	return strings.TrimSpace(text)
}

// Offer is a schema.org Offer for a single price.
type Offer struct {
	Type          string `json:"@type"`
	Price         string `json:"price"`
	PriceCurrency string `json:"priceCurrency"`
	Availability  string `json:"availability"`
	URL           string `json:"url,omitempty"`
}

// AggregateOffer is a schema.org AggregateOffer for a price range.
type AggregateOffer struct {
	Type          string `json:"@type"`
	LowPrice      string `json:"lowPrice"`
	HighPrice     string `json:"highPrice"`
	PriceCurrency string `json:"priceCurrency"`
	OfferCount    int    `json:"offerCount"`
	Availability  string `json:"availability"`
	URL           string `json:"url,omitempty"`
}

var (
	poundAmount = regexp.MustCompile(`£\s?((?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d{1,2})?)`)
	freeWord    = regexp.MustCompile(`(?i)\bfree\b`)
)

// buildOffers turns free-text cost into schema.org offers. It returns nil when
// no price can be read: a guessed price is worse than none.
func buildOffers(cost, sourceURL, eventURL string) any {
	var amounts []float64
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.ReplaceAll(s, ",", "")
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || seen[s] {
			return
		}
		seen[s] = true
		amounts = append(amounts, f)
	}
	for _, m := range poundAmount.FindAllStringSubmatch(cost, -1) {
		add(m[1])
	}
	if freeWord.MatchString(cost) {
		add("0")
	}
	if len(amounts) == 0 {
		return nil
	}
	sort.Float64s(amounts)
	url := sourceURL
	if url == "" {
		url = eventURL
	}
	const inStock = "https://schema.org/InStock"
	if len(amounts) == 1 {
		return Offer{Type: "Offer", Price: formatPrice(amounts[0]), PriceCurrency: "GBP", Availability: inStock, URL: url}
	}
	return AggregateOffer{
		Type: "AggregateOffer", LowPrice: formatPrice(amounts[0]), HighPrice: formatPrice(amounts[len(amounts)-1]),
		PriceCurrency: "GBP", OfferCount: len(amounts), Availability: inStock, URL: url,
	}
}

// formatPrice renders 5 -> "5", 14.3 -> "14.30", 0 -> "0".
func formatPrice(f float64) string {
	if f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', 2, 64)
}

// metaDescription is the plain-text description used for <meta name=description>,
// og:description and JSON-LD. Short or missing descriptions get the date and
// venue appended so the snippet is never empty or generic.
func metaDescription(desc string, start time.Time, place, city string, loc *time.Location) string {
	base := strings.TrimSpace(stripMarkdown(desc))
	if len(base) >= 70 {
		return truncateText(base, 160)
	}
	var parts []string
	if !start.IsZero() {
		parts = append(parts, shortDate(start, loc))
	}
	if place != "" {
		v := place
		if city != "" && !strings.Contains(place, city) {
			v += ", " + city
		}
		parts = append(parts, "at "+v)
	}
	if len(parts) == 0 {
		return base
	}
	suffix := strings.Join(parts, " ") + "."
	if base == "" {
		return truncateText(suffix, 160)
	}
	return truncateText(base+" — "+suffix, 160)
}

// StripMarkdownInline is stripMarkdown with every run of whitespace, newlines
// included, collapsed to one space so paragraph and heading boundaries read as
// separate sentences in meta descriptions.
func StripMarkdownInline(text string) string {
	return strings.Join(strings.Fields(stripMarkdown(text)), " ")
}
