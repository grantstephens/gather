package seo

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/pocketbase/pocketbase/core"
)

var srcAttrPattern = regexp.MustCompile(`(?i)src\s*=\s*["'](https?://[^"']+)["']`)

// ExtractExternalOrigins returns the unique HTTPS origins found in src="..."
// attributes within the given HTML snippet (e.g. custom_head).
func ExtractExternalOrigins(html string) []string {
	seen := make(map[string]bool)
	var origins []string
	for _, m := range srcAttrPattern.FindAllStringSubmatch(html, -1) {
		u, err := url.Parse(m[1])
		if err != nil || u.Host == "" {
			continue
		}
		origin := fmt.Sprintf("%s://%s", u.Scheme, u.Host)
		if !seen[origin] {
			seen[origin] = true
			origins = append(origins, origin)
		}
	}
	return origins
}

// OriginFromURL extracts the scheme://host origin from a URL string.
// Returns empty string for relative paths or unparseable URLs.
func OriginFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return ""
	}
	return fmt.Sprintf("%s://%s", u.Scheme, u.Host)
}

// SiteCSP is the policy for the site configured by the settings record: the
// origins custom_head loads from, the Umami script's and, when analytics are
// collected on another host, that host.
func SiteCSP(settings *core.Record) string {
	origins := ExtractExternalOrigins(settings.GetString("custom_head"))
	if o := OriginFromURL(settings.GetString("umami_src")); o != "" {
		origins = append(origins, o)
	}
	return BuildCSP(origins, OriginFromURL(settings.GetString("umami_host_url")))
}

// BuildCSP returns the full Content-Security-Policy header value.
// extraOrigins (derived from custom_head) are added to script-src and connect-src.
func BuildCSP(extraOrigins []string, connectOrigins ...string) string {
	scriptSrc := "'self' 'sha256-tBGiZqQH9MMf5f20bIZnnQz1p4lvVBHKyBmzgeAIBcE=' 'unsafe-hashes' 'sha256-MhtPZXr7+LpJUY5qtMutB+qWfQtMaPccfe7QXtCcEYc='"
	connectSrc := "'self' https://nominatim.openstreetmap.org"
	if len(extraOrigins) > 0 {
		extra := strings.Join(extraOrigins, " ")
		scriptSrc += " " + extra
		connectSrc += " " + extra
	}
	for _, origin := range connectOrigins {
		if origin != "" {
			connectSrc += " " + origin
		}
	}
	return fmt.Sprintf(
		"default-src 'self'; "+
			"img-src 'self' https://*.tile.openstreetmap.org data: blob:; "+
			"style-src 'self' 'unsafe-inline'; "+
			"font-src 'self'; "+
			"script-src %s; "+
			"connect-src %s; "+
			"frame-ancestors 'none'; "+
			"object-src 'none'; "+
			"form-action 'self'; "+
			"base-uri 'self'",
		scriptSrc, connectSrc,
	)
}
