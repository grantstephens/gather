// Package instance wires one Gather site onto a PocketBase app. The gather binary
// runs a single one; a host can run many in one process.
package instance

import (
	"encoding/json"
	"errors"
	"html"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	dbx "github.com/pocketbase/dbx"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/hook"

	"github.com/grantstephens/gather/internal/access"
	"github.com/grantstephens/gather/internal/activitypub"
	"github.com/grantstephens/gather/internal/background"
	"github.com/grantstephens/gather/internal/cron"
	"github.com/grantstephens/gather/internal/hooks"
	"github.com/grantstephens/gather/internal/ical"
	"github.com/grantstephens/gather/internal/middleware"
	"github.com/grantstephens/gather/internal/newsletter"
	"github.com/grantstephens/gather/internal/recurrence"
	"github.com/grantstephens/gather/internal/rss"
	"github.com/grantstephens/gather/internal/seo"
	"github.com/grantstephens/gather/internal/tz"
	_ "github.com/grantstephens/gather/migrations"
)

// shutdownWait fits inside the 10 seconds Docker gives a container to stop.
const shutdownWait = 8 * time.Second

const defaultFavicon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="6" fill="#6366f1"/><rect x="6" y="4" width="20" height="24" rx="3" fill="#fff"/><rect x="10" y="3" width="2" height="4" rx="1" fill="#6366f1"/><rect x="20" y="3" width="2" height="4" rx="1" fill="#6366f1"/><line x1="6" y1="12" x2="26" y2="12" stroke="#e0e0e0" stroke-width="1"/><circle cx="12" cy="17" r="1.5" fill="#6366f1"/><circle cx="16" cy="17" r="1.5" fill="#6366f1"/><circle cx="20" cy="17" r="1.5" fill="#6366f1"/><circle cx="12" cy="22" r="1.5" fill="#6366f1"/><circle cx="16" cy="22" r="1.5" fill="#6366f1"/></svg>`

// Config is what a site needs to know about where it runs.
type Config struct {
	// BaseURL is the public URL. Empty falls back to the Application URL setting.
	BaseURL string
	// Location is the zone events happen in. Required. A data directory from
	// before v1.7.0 has to be migrated with this set to the process zone (TZ).
	Location *time.Location
	// TrustedProxyHeader carries the client IP when behind a reverse proxy.
	TrustedProxyHeader string
	// Frontend is the built single-page app (frontend/dist).
	Frontend fs.FS
	// Dev proxies the frontend to Vite and disables compression.
	Dev bool
	// LogStdout makes Open print all logs to stdout.
	LogStdout bool
}

func init() {
	seo.NewsletterOffered = newsletter.Available
}

// groupIPv6 makes the rate limiter count an IPv6 network as one client. A
// connection usually gets a whole /64, and often a /56 or /48, so counting single
// addresses would not limit anyone. The activity log shows the network too.
func groupIPv6(e *core.RequestEvent, proxyHeader string) {
	ip, err := netip.ParseAddr(e.RealIP())
	if err != nil || ip.Unmap().Is4() {
		return
	}
	network := netip.PrefixFrom(ip.WithZone(""), 48).Masked().Addr().String()
	if proxyHeader != "" {
		e.Request.Header.Set(proxyHeader, network)
	} else {
		e.Request.RemoteAddr = netip.AddrPortFrom(netip.MustParseAddr(network), 0).String()
	}
}

// Register adds Gather's hooks, routes and cron jobs to app. Call it before the
// app is served.
func Register(app core.App, cfg Config) {
	tz.Set(app, cfg.Location)

	// Stop cron and let background work finish before the databases close. The
	// priority puts this after the HTTP server's own shutdown.
	app.OnTerminate().Bind(&hook.Handler[*core.TerminateEvent]{
		Priority: 999,
		Func: func(e *core.TerminateEvent) error {
			e.App.Cron().Stop()
			background.Cancel(e.App)
			if !background.WaitTimeout(e.App, shutdownWait) {
				log.Println("Warning: background work still running at shutdown")
			}
			return e.Next()
		},
	})

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		// Enable daily backups by default if not already configured
		if se.App.Settings().Backups.Cron == "" {
			se.App.Settings().Backups.Cron = "0 3 * * *" // 3 AM daily
			se.App.Settings().Backups.CronMaxKeep = 7    // keep 7 backups
			if err := se.App.Save(se.App.Settings()); err != nil {
				log.Println("Warning: failed to configure default backup schedule:", err)
			}
		}

		// Configure rate limits (skip for superusers — PocketBase handles that automatically)
		appSettings := se.App.Settings()
		appSettings.RateLimits.Enabled = true
		appSettings.RateLimits.Rules = []core.RateLimitRule{
			// Everyone: a free account must not lift the limit on guessing passwords
			{Label: "*:auth", MaxRequests: 10, Duration: 60},
			// Each of these emails an address the sender chose, and accounts are free
			{Label: "*:requestEmailChange", MaxRequests: 5, Duration: 3600},
			{Label: "*:requestVerification", MaxRequests: 5, Duration: 3600},
			{Label: "*:requestPasswordReset", MaxRequests: 10, Duration: 3600},
			// ActivityPub inboxes: every POST makes us fetch a URL the sender chose
			{Label: "POST /ap/", MaxRequests: 60, Duration: 60},
			// Guests: tight limits to prevent brute force / spam
			{Label: "*:create", MaxRequests: 20, Duration: 60, Audience: core.RateLimitRuleAudienceGuest},
			{Label: "/api/search", MaxRequests: 60, Duration: 60, Audience: core.RateLimitRuleAudienceGuest},
			{Label: "/api/events/expanded", MaxRequests: 120, Duration: 60, Audience: core.RateLimitRuleAudienceGuest},
			// trailing-slash prefix matches /feed/tag/<name> and /ics/tag/<name>
			{Label: "/feed/tag/", MaxRequests: 30, Duration: 60, Audience: core.RateLimitRuleAudienceGuest},
			{Label: "/ics/tag/", MaxRequests: 30, Duration: 60, Audience: core.RateLimitRuleAudienceGuest},
			// newsletter signup: stops bots using us to mail confirmation emails to strangers
			{Label: "/api/newsletter/subscribe", MaxRequests: 5, Duration: 60, Audience: core.RateLimitRuleAudienceGuest},
			// Registration is open, so creating stays limited for members too.
			// Superusers have no limits.
			{Label: "*:create", MaxRequests: 60, Duration: 60, Audience: core.RateLimitRuleAudienceAuth},
			// Authenticated users: very high limits — effectively no restriction
			{Label: "/api/search", MaxRequests: 1000, Duration: 60, Audience: core.RateLimitRuleAudienceAuth},
			{Label: "/api/events/expanded", MaxRequests: 1000, Duration: 60, Audience: core.RateLimitRuleAudienceAuth},
			{Label: "/feed/tag/", MaxRequests: 1000, Duration: 60, Audience: core.RateLimitRuleAudienceAuth},
			{Label: "/ics/tag/", MaxRequests: 1000, Duration: 60, Audience: core.RateLimitRuleAudienceAuth},
			{Label: "/api/newsletter/subscribe", MaxRequests: 1000, Duration: 60, Audience: core.RateLimitRuleAudienceAuth},
		}
		// Note: these rules are written to the DB on every startup, so any changes
		// made via the admin dashboard will be reverted on restart.
		if err := se.App.Save(appSettings); err != nil {
			log.Println("Warning: failed to configure rate limits:", err)
		}

		// Trust the reverse proxy's client-IP header so RealIP() (and therefore
		// the rate limit rules above) key off the actual client, not the proxy.
		// Only set this if the app is unreachable except through that proxy —
		// otherwise a request can spoof the header and forge its own rate-limit bucket.
		if header := cfg.TrustedProxyHeader; header != "" {
			appSettings.TrustedProxy.Headers = []string{header}
		} else {
			appSettings.TrustedProxy.Headers = nil
		}
		if err := se.App.Save(appSettings); err != nil {
			log.Println("Warning: failed to configure trusted proxy header:", err)
		}
		se.Router.Bind(&hook.Handler[*core.RequestEvent]{
			Priority: apis.DefaultRateLimitMiddlewarePriority - 1,
			Func: func(e *core.RequestEvent) error {
				groupIPv6(e, cfg.TrustedProxyHeader)
				return e.Next()
			},
		})

		// Build initial CSP from custom_head setting
		var cachedCSP atomic.Value
		if s, err := se.App.FindFirstRecordByFilter("settings", ""); err == nil {
			cachedCSP.Store(seo.SiteCSP(s))
		} else {
			cachedCSP.Store(seo.BuildCSP(nil))
		}

		// Refresh CSP whenever settings are updated
		se.App.OnRecordAfterUpdateSuccess("settings").BindFunc(func(e *core.RecordEvent) error {
			cachedCSP.Store(seo.SiteCSP(e.Record))
			return e.Next()
		})

		// Security headers middleware
		se.Router.BindFunc(func(e *core.RequestEvent) error {
			path := e.Request.URL.Path
			h := e.Response.Header()

			// Apply to all routes
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("X-Permitted-Cross-Domain-Policies", "none")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			// Event images and the newsletter open pixel are loaded straight from email
			// clients (webmail that doesn't proxy images), so they must be cross-origin.
			if strings.HasPrefix(path, "/api/files/") || strings.HasPrefix(path, "/newsletter/open/") {
				h.Set("Cross-Origin-Resource-Policy", "cross-origin")
			} else {
				h.Set("Cross-Origin-Resource-Policy", "same-origin")
			}
			h.Set("Permissions-Policy", "accelerometer=(), autoplay=(), camera=(), display-capture=(), encrypted-media=(), fullscreen=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), midi=(), payment=(), picture-in-picture=(), publickey-credentials-get=(), screen-wake-lock=(), usb=(), web-share=()")

			// CSP only for frontend routes — skip admin UI and API
			if !strings.HasPrefix(path, "/_/") && !strings.HasPrefix(path, "/api/") {
				h.Set("Content-Security-Policy", cachedCSP.Load().(string))
			}

			// Short cache for public read-only API list/view endpoints (GET only, no auth)
			if strings.HasPrefix(path, "/api/collections/") && e.Request.Method == "GET" &&
				e.Request.Header.Get("Authorization") == "" {
				h.Set("Cache-Control", "public, max-age=60, stale-while-revalidate=30, stale-if-error=3600")
				h.Set("Vary", "Authorization")
			}

			// Cache uploaded file downloads (images etc.) — content-addressed by filename
			if strings.HasPrefix(path, "/api/files/") && e.Request.Method == "GET" {
				h.Set("Cache-Control", "public, max-age=604800, stale-while-revalidate=86400, stale-if-error=2592000")
			}

			// Feed, AP, embed, admin UI, and API endpoints aren't meant for search results —
			// tell crawlers not to index them (belt-and-suspenders alongside robots.txt)
			if strings.HasPrefix(path, "/feed") || strings.HasPrefix(path, "/ics") ||
				strings.HasPrefix(path, "/federation") || strings.HasPrefix(path, "/embed") ||
				strings.HasPrefix(path, "/_/") ||
				// uploaded images are used in share previews and structured data
				(strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/api/files/")) {
				h.Set("X-Robots-Tag", "noindex, nofollow")
			}

			return e.Next()
		})

		// Bot/human HTML differs per route, so shared caches must key on User-Agent
		// (otherwise Googlebot is served the cached SPA shell after any human visit).
		se.Router.BindFunc(middleware.VaryUserAgent)

		// With federation switched off, none of the ActivityPub endpoints exist.
		se.Router.BindFunc(activitypub.GateMiddleware(se.App))

		// Compression middleware (zstd, gzip, deflate via klauspost/compress)
		// Skip in dev: compressWriter doesn't implement http.Hijacker, breaking Vite HMR WebSocket upgrades
		if !cfg.Dev {
			se.Router.BindFunc(middleware.Compress)
		}

		// Initialize AP keypair on first run
		if err := activitypub.EnsureKeypair(se.App); err != nil {
			log.Println("Warning: failed to ensure AP keypair:", err)
		}

		// Serve embedded frontend
		frontend := cfg.Frontend

		baseURL := cfg.BaseURL
		if baseURL == "" {
			baseURL = se.App.Settings().Meta.AppURL
		}
		if baseURL == "" {
			baseURL = "http://127.0.0.1:8090"
		}

		// Build SPA index.html with injected instance metadata
		var spaHTML []byte
		if rawHTML, err := fs.ReadFile(frontend, "index.html"); err == nil {
			spaHTML = rawHTML
			if s, err := se.App.FindFirstRecordByFilter("settings", ""); err == nil {
				page := string(rawHTML)
				if name := s.GetString("instance_name"); name != "" {
					page = strings.Replace(page, "<title>Gather</title>", "<title>"+html.EscapeString(name)+"</title>", 1)
				}
				if desc := s.GetString("instance_description"); desc != "" {
					page = strings.Replace(page,
						`content="Community events calendar — discover upcoming events near you."`,
						`content="`+html.EscapeString(desc)+`"`, 1)
				}
				spaHTML = []byte(page)
			}
		}
		serveSPA := func(re *core.RequestEvent) error {
			re.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
			re.Response.Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=60, stale-if-error=86400")
			_, err := re.Response.Write(spaHTML)
			return err
		}

		// Home page for real visitors: same SPA shell, but with a server-rendered
		// snapshot of the first event card spliced into an #app-shell sibling div
		// so the LCP image starts loading before the JS bundle even executes.
		// main.tsx removes #app-shell right after the client app mounts.
		serveHomeSPA := func(re *core.RequestEvent) error {
			page := spaHTML
			if shell, err := seo.GenerateHomeShell(se.App, baseURL); err == nil && shell != "" {
				page = []byte(strings.Replace(string(spaHTML),
					`<div id="app"></div>`,
					`<div id="app-shell">`+shell+`</div><div id="app"></div>`, 1))
			}
			re.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
			re.Response.Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=60, stale-if-error=86400")
			_, err := re.Response.Write(page)
			return err
		}

		// RSS feeds
		se.Router.GET("/feed.rss", func(re *core.RequestEvent) error {
			data, err := rss.GenerateFeed(se.App, baseURL, "")
			if err != nil {
				return re.InternalServerError("Failed to generate feed", err)
			}
			re.Response.Header().Set("Content-Type", "application/rss+xml")
			re.Response.Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=60, stale-if-error=3600")
			return re.Blob(200, "application/rss+xml", data)
		})

		se.Router.GET("/feed/tag/{tagname}", func(re *core.RequestEvent) error {
			tagname := re.Request.PathValue("tagname")
			// Strip .rss extension if present
			tagname = strings.TrimSuffix(tagname, ".rss")
			tag, err := se.App.FindFirstRecordByFilter("tags", "name = {:name}", map[string]any{"name": tagname})
			if err != nil {
				return re.NotFoundError("Tag not found", err)
			}
			data, err := rss.GenerateTagFeed(se.App, baseURL, tag)
			if err != nil {
				return re.InternalServerError("Failed to generate feed", err)
			}
			re.Response.Header().Set("Content-Type", "application/rss+xml")
			re.Response.Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=60, stale-if-error=3600")
			return re.Blob(200, "application/rss+xml", data)
		})

		// ICS feeds
		se.Router.GET("/feed.ics", func(re *core.RequestEvent) error {
			data, err := ical.GenerateFeed(se.App, baseURL, "")
			if err != nil {
				return re.InternalServerError("Failed to generate feed", err)
			}
			re.Response.Header().Set("Content-Type", "text/calendar")
			re.Response.Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=60, stale-if-error=3600")
			return re.Blob(200, "text/calendar", data)
		})

		se.Router.GET("/ics/tag/{tagname}", func(re *core.RequestEvent) error {
			tagname := re.Request.PathValue("tagname")
			tag, err := se.App.FindFirstRecordByFilter("tags", "name = {:name}", map[string]any{"name": tagname})
			if err != nil {
				return re.NotFoundError("Tag not found", err)
			}
			filter := "tags.id ?= '" + tag.Id + "'"
			data, err := ical.GenerateFeed(se.App, baseURL, filter)
			if err != nil {
				return re.InternalServerError("Failed to generate feed", err)
			}
			re.Response.Header().Set("Content-Type", "text/calendar")
			re.Response.Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=60, stale-if-error=3600")
			return re.Blob(200, "text/calendar", data)
		})

		se.Router.GET("/ics/event/{id}", func(re *core.RequestEvent) error {
			id := re.Request.PathValue("id")
			info, err := re.RequestInfo()
			if err != nil {
				return err
			}
			event, err := access.Event(se.App, info, id)
			if err != nil {
				return re.NotFoundError("Event not found", err)
			}
			data, err := ical.GenerateSingleEvent(se.App, baseURL, id)
			if err != nil {
				return re.NotFoundError("Event not found", err)
			}
			re.Response.Header().Set("Content-Type", "text/calendar")
			// only staff can see an unpublished event, so no cache may keep a copy
			cacheControl := "private, no-store"
			if event.GetString("status") == "published" {
				cacheControl = "public, max-age=300, stale-while-revalidate=60, stale-if-error=3600"
			}
			re.Response.Header().Set("Cache-Control", cacheControl)
			return re.Blob(200, "text/calendar", data)
		})

		// Sitemap
		se.Router.GET("/sitemap.xml", func(re *core.RequestEvent) error {
			data, err := seo.GenerateSitemap(se.App, baseURL)
			if err != nil {
				return re.InternalServerError("Failed to generate sitemap", err)
			}
			re.Response.Header().Set("Cache-Control", "public, max-age=3600, stale-while-revalidate=300, stale-if-error=86400")
			return re.Blob(200, "application/xml", data)
		})

		// Robots.txt
		se.Router.GET("/robots.txt", func(re *core.RequestEvent) error {
			content := seo.BuildRobotsTxt(baseURL)
			re.Response.Header().Set("Cache-Control", "public, max-age=86400, stale-if-error=604800")
			return re.String(200, content)
		})

		// llms.txt — machine-readable summary for AI agents browsing the site
		se.Router.GET("/llms.txt", func(re *core.RequestEvent) error {
			settings, err := se.App.FindFirstRecordByFilter("settings", "")
			instanceName := "Gather"
			description := ""
			if err == nil {
				if n := settings.GetString("instance_name"); n != "" {
					instanceName = n
				}
				description = settings.GetString("instance_description")
			}
			_, aboutErr := se.App.FindFirstRecordByFilter("pages", "slug = 'about'")
			content := seo.BuildLLMsTxt(baseURL, instanceName, description, aboutErr == nil, !seo.PicksHidden(se.App))
			re.Response.Header().Set("Cache-Control", "public, max-age=3600, stale-while-revalidate=300, stale-if-error=86400")
			re.Response.Header().Set("Content-Type", "text/plain; charset=utf-8")
			return re.String(200, content)
		})

		// ai-catalog.json (ARD predecessor path) / ard.json (current ARD path) —
		// machine-readable capability manifest for AI agent registries.
		// Served at both paths: current Lighthouse (13.5.0) still resolves only
		// the predecessor /.well-known/ai-catalog.json path, while the ARD v0.91
		// spec itself requires /.well-known/ard.json. See
		// https://github.com/GoogleChrome/lighthouse/issues/17251
		aiCatalogHandler := func(re *core.RequestEvent) error {
			settings, err := se.App.FindFirstRecordByFilter("settings", "")
			instanceName := "Gather"
			if err == nil {
				if n := settings.GetString("instance_name"); n != "" {
					instanceName = n
				}
			}
			data, err := seo.BuildAICatalogJSON(baseURL, instanceName)
			if err != nil {
				return re.InternalServerError("Failed to build AI catalog", err)
			}
			re.Response.Header().Set("Cache-Control", "public, max-age=3600, stale-while-revalidate=300, stale-if-error=86400")
			return re.Blob(200, "application/json", data)
		}
		se.Router.GET("/.well-known/ai-catalog.json", aiCatalogHandler)
		se.Router.GET("/.well-known/ard.json", aiCatalogHandler)
		se.Router.GET("/ai-catalog.json", aiCatalogHandler)

		// ActivityPub actor
		se.Router.GET("/ap/actor", func(re *core.RequestEvent) error {
			actor, err := activitypub.GetActor(se.App, baseURL)
			if err != nil {
				return re.InternalServerError("Failed to get actor", err)
			}
			data, err := actor.ToJSON()
			if err != nil {
				return re.InternalServerError("Failed to serialize actor", err)
			}
			re.Response.Header().Set("Content-Type", "application/activity+json")
			re.Response.Header().Set("Cache-Control", "public, max-age=3600, stale-if-error=86400")
			return re.Blob(200, "application/activity+json", data)
		})

		// Webfinger
		se.Router.GET("/.well-known/webfinger", func(re *core.RequestEvent) error {
			resource := re.Request.URL.Query().Get("resource")
			if resource == "" {
				return re.BadRequestError("Missing resource parameter", nil)
			}
			data, err := activitypub.HandleWebfingerFor(se.App, resource, baseURL)
			if err != nil {
				return re.NotFoundError("Resource not found", err)
			}
			re.Response.Header().Set("Content-Type", "application/jrd+json")
			re.Response.Header().Set("Cache-Control", "public, max-age=3600, stale-if-error=86400")
			return re.Blob(200, "application/jrd+json", data)
		})

		// ActivityPub outbox
		se.Router.GET("/ap/outbox", func(re *core.RequestEvent) error {
			page := 0
			if p := re.Request.URL.Query().Get("page"); p != "" {
				if n, err := strconv.Atoi(p); err == nil && n >= 0 {
					page = n
				}
			}
			data, err := activitypub.GetOutbox(se.App, baseURL, page)
			if err != nil {
				return re.InternalServerError("Failed to get outbox", err)
			}
			re.Response.Header().Set("Content-Type", "application/activity+json")
			re.Response.Header().Set("Cache-Control", "public, max-age=300, stale-if-error=3600")
			return re.Blob(200, "application/activity+json", data)
		})

		// ActivityPub followers collection: a count, not who they are
		se.Router.GET("/ap/actor/followers", func(re *core.RequestEvent) error {
			total, err := se.App.CountRecords("ap_followers")
			if err != nil {
				return re.InternalServerError("Failed to get followers", err)
			}
			data, err := json.Marshal(activitypub.OrderedCollection{
				Context:    "https://www.w3.org/ns/activitystreams",
				Type:       "OrderedCollection",
				ID:         baseURL + "/ap/actor/followers",
				TotalItems: int(total),
			})
			if err != nil {
				return re.InternalServerError("Failed to serialize followers", err)
			}
			re.Response.Header().Set("Cache-Control", "public, max-age=60, stale-if-error=3600")
			return re.Blob(200, "application/activity+json", data)
		})

		// ActivityPub inbox
		se.Router.POST("/ap/inbox", func(re *core.RequestEvent) error {
			if err := activitypub.HandleInbox(se.App, baseURL, re.Request); err != nil {
				if errors.Is(err, activitypub.ErrUnauthorized) {
					return re.Error(http.StatusUnauthorized, "unauthorized", err)
				}
				return re.InternalServerError("Failed to process activity", err)
			}
			return re.NoContent(202)
		})

		// Relay actor: Mobilizon instances follow this to list our events
		se.Router.GET("/ap/relay", func(re *core.RequestEvent) error {
			b, err := activitypub.RelayActorJSON(se.App, baseURL)
			if err != nil {
				return re.InternalServerError("relay actor", err)
			}
			return re.Blob(200, "application/activity+json", b)
		})
		se.Router.POST("/ap/relay/inbox", func(re *core.RequestEvent) error {
			if err := activitypub.HandleRelayInbox(se.App, baseURL, re.Request); err != nil {
				if errors.Is(err, activitypub.ErrUnauthorized) {
					return re.Error(http.StatusUnauthorized, "unauthorized", err)
				}
				return re.InternalServerError("relay inbox", err)
			}
			return re.NoContent(202)
		})
		for _, which := range []string{"followers", "outbox"} {
			se.Router.GET("/ap/relay/"+which, func(re *core.RequestEvent) error {
				data, err := activitypub.RelayCollection(se.App, baseURL, which)
				if err != nil {
					return re.InternalServerError("Failed to get collection", err)
				}
				re.Response.Header().Set("Cache-Control", "public, max-age=60, stale-if-error=3600")
				return re.Blob(200, "application/activity+json", data)
			})
		}
		// Anything else under /ap/ doesn't exist, rather than being the web app
		se.Router.GET("/ap/{path...}", func(re *core.RequestEvent) error {
			return re.NotFoundError("", nil)
		})
		// Place and town actors (Groups), created on first request
		se.Router.GET("/ap/actor/{kind}/{ref}", func(re *core.RequestEvent) error {
			data, err := activitypub.SubjectActorJSON(se.App, baseURL, re.Request.PathValue("kind"), re.Request.PathValue("ref"))
			if err != nil {
				if errors.Is(err, activitypub.ErrSubjectNotFound) {
					return re.NotFoundError("Actor not found", nil)
				}
				return re.InternalServerError("Failed to get actor", err)
			}
			re.Response.Header().Set("Cache-Control", "public, max-age=3600, stale-if-error=86400")
			return re.Blob(200, "application/activity+json", data)
		})
		for _, which := range []string{"followers", "outbox"} {
			which := which
			se.Router.GET("/ap/actor/{kind}/{ref}/"+which, func(re *core.RequestEvent) error {
				data, err := activitypub.SubjectCollection(se.App, baseURL, re.Request.PathValue("kind"), re.Request.PathValue("ref"), which)
				if err != nil {
					if errors.Is(err, activitypub.ErrSubjectNotFound) {
						return re.NotFoundError("Actor not found", nil)
					}
					return re.InternalServerError("Failed to get collection", err)
				}
				re.Response.Header().Set("Cache-Control", "public, max-age=60, stale-if-error=3600")
				return re.Blob(200, "application/activity+json", data)
			})
		}
		se.Router.GET("/ap/actor/{kind}/{ref}/events/{id}", func(re *core.RequestEvent) error {
			body, status := activitypub.SubjectEventObject(se.App, baseURL, re.Request.PathValue("kind"), re.Request.PathValue("ref"), re.Request.PathValue("id"))
			return re.Blob(status, "application/activity+json", body)
		})
		se.Router.POST("/ap/actor/{kind}/{ref}/inbox", func(re *core.RequestEvent) error {
			err := activitypub.HandleSubjectInbox(se.App, baseURL, re.Request.PathValue("kind"), re.Request.PathValue("ref"), re.Request)
			switch {
			case errors.Is(err, activitypub.ErrSubjectNotFound):
				return re.NotFoundError("Actor not found", nil)
			case errors.Is(err, activitypub.ErrUnauthorized):
				return re.Error(http.StatusUnauthorized, "unauthorized", err)
			case err != nil:
				return re.InternalServerError("Failed to process activity", err)
			}
			return re.NoContent(202)
		})
		se.Router.GET("/ap/events/{id}", func(re *core.RequestEvent) error {
			body, status := activitypub.EventObject(se.App, baseURL, re.Request.PathValue("id"))
			return re.Blob(status, "application/activity+json", body)
		})

		// Favicon route - serves favicon from settings, with default SVG fallback
		se.Router.GET("/favicon.ico", func(re *core.RequestEvent) error {
			settings, err := se.App.FindFirstRecordByFilter("settings", "")
			if err == nil {
				favicon := settings.GetString("favicon")
				if favicon != "" {
					fs, err := se.App.NewFilesystem()
					if err == nil {
						defer fs.Close()

						filePath := settings.BaseFilesPath() + "/" + favicon
						reader, err := fs.GetReader(filePath)
						if err == nil {
							defer reader.Close()

							contentType := "image/svg+xml"
							if strings.HasSuffix(favicon, ".png") {
								contentType = "image/png"
							} else if strings.HasSuffix(favicon, ".webp") {
								contentType = "image/webp"
							} else if strings.HasSuffix(favicon, ".jpg") || strings.HasSuffix(favicon, ".jpeg") {
								contentType = "image/jpeg"
							} else if strings.HasSuffix(favicon, ".ico") {
								contentType = "image/x-icon"
							}

							re.Response.Header().Set("Content-Type", contentType)
							re.Response.Header().Set("Cache-Control", "public, max-age=3600, stale-while-revalidate=300, stale-if-error=86400")
							re.Response.WriteHeader(http.StatusOK)
							_, err = io.Copy(re.Response, reader)
							return err
						}
					}
				}
			}

			// Default SVG favicon
			re.Response.Header().Set("Content-Type", "image/svg+xml")
			re.Response.Header().Set("Cache-Control", "public, max-age=3600, stale-while-revalidate=300, stale-if-error=86400")
			re.Response.WriteHeader(http.StatusOK)
			_, err = re.Response.Write([]byte(defaultFavicon))
			return err
		})

		// Nearby places — GET /api/places/nearby?lat=X&lon=Y&radius=km
		se.Router.GET("/api/places/nearby", func(re *core.RequestEvent) error {
			latStr := re.Request.URL.Query().Get("lat")
			lonStr := re.Request.URL.Query().Get("lon")
			radiusStr := re.Request.URL.Query().Get("radius")

			if latStr == "" || lonStr == "" {
				return re.BadRequestError("lat and lon are required", nil)
			}

			lat, err := strconv.ParseFloat(latStr, 64)
			if err != nil || lat < -90 || lat > 90 {
				return re.BadRequestError("invalid lat", nil)
			}
			lon, err := strconv.ParseFloat(lonStr, 64)
			if err != nil || lon < -180 || lon > 180 {
				return re.BadRequestError("invalid lon", nil)
			}

			radius := 10.0 // default 10 km
			if radiusStr != "" {
				if r, err := strconv.ParseFloat(radiusStr, 64); err == nil && r > 0 && r <= 500 {
					radius = r
				}
			}

			// Use PocketBase filter with geoDistance function
			filter := "status = 'approved' && geoDistance(location.lon, location.lat, {:lon}, {:lat}) <= {:radius}"
			nearby, err := se.App.FindRecordsByFilter(
				"places",
				filter,
				"",
				50,
				0,
				dbx.Params{"lat": lat, "lon": lon, "radius": radius},
			)
			if err != nil {
				return re.InternalServerError("Failed to query nearby places", err)
			}

			type placeResult struct {
				ID          string  `json:"id"`
				Name        string  `json:"name"`
				Address     string  `json:"address,omitempty"`
				City        string  `json:"city,omitempty"`
				CountryCode string  `json:"country_code,omitempty"`
				Lat         float64 `json:"lat"`
				Lon         float64 `json:"lon"`
				Status      string  `json:"status"`
			}
			results := make([]placeResult, 0, len(nearby))
			for _, p := range nearby {
				loc := p.GetGeoPoint("location")
				results = append(results, placeResult{
					ID:          p.Id,
					Name:        p.GetString("name"),
					Address:     p.GetString("address"),
					City:        p.GetString("city"),
					CountryCode: p.GetString("country_code"),
					Lat:         loc.Lat,
					Lon:         loc.Lon,
					Status:      p.GetString("status"),
				})
			}

			re.Response.Header().Set("Cache-Control", "public, max-age=60, stale-while-revalidate=30, stale-if-error=3600")
			return re.JSON(200, results)
		})

		// Unified search endpoint
		se.Router.GET("/api/search", func(re *core.RequestEvent) error {
			q := strings.TrimSpace(re.Request.URL.Query().Get("q"))
			if len(q) < 2 {
				return re.JSON(200, map[string]any{
					"events": []any{},
					"places": []any{},
					"tags":   []any{},
				})
			}

			limit := 20
			if l, err := strconv.Atoi(re.Request.URL.Query().Get("limit")); err == nil && l > 0 && l <= 50 {
				limit = l
			}

			// Search events
			events, _ := se.App.FindRecordsByFilter(
				"events",
				"status = 'published' && (title ~ {:q} || description ~ {:q})",
				"-start_datetime",
				limit,
				0,
				dbx.Params{"q": q},
			)

			// Expand place and tags for events
			eventResults := make([]map[string]any, 0, len(events))
			for _, e := range events {
				ev := map[string]any{
					"id":             e.Id,
					"collectionId":   e.Collection().Id, // the client needs it to build image URLs
					"slug":           e.GetString("slug"),
					"title":          e.GetString("title"),
					"description":    e.GetString("description"),
					"start_datetime": e.GetString("start_datetime"),
					"end_datetime":   e.GetString("end_datetime"),
					"status":         e.GetString("status"),
					"image":          e.GetString("image"),
				}
				expand := map[string]any{}
				if placeID := e.GetString("place"); placeID != "" {
					if place, err := se.App.FindRecordById("places", placeID); err == nil {
						expand["place"] = map[string]any{
							"id":      place.Id,
							"name":    place.GetString("name"),
							"address": place.GetString("address"),
							"city":    place.GetString("city"),
						}
					}
				}
				tagIDs := e.GetStringSlice("tags")
				if len(tagIDs) > 0 {
					tagList := make([]map[string]any, 0, len(tagIDs))
					for _, tid := range tagIDs {
						if tag, err := se.App.FindRecordById("tags", tid); err == nil {
							tagList = append(tagList, map[string]any{
								"id":    tag.Id,
								"name":  tag.GetString("name"),
								"color": tag.GetString("color"),
							})
						}
					}
					expand["tags"] = tagList
				}
				if len(expand) > 0 {
					ev["expand"] = expand
				}
				eventResults = append(eventResults, ev)
			}

			// Search places
			places, _ := se.App.FindRecordsByFilter(
				"places",
				"status = 'approved' && (name ~ {:q} || address ~ {:q} || city ~ {:q})",
				"name",
				limit,
				0,
				dbx.Params{"q": q},
			)
			placeResults := make([]map[string]any, 0, len(places))
			for _, p := range places {
				placeResults = append(placeResults, map[string]any{
					"id":      p.Id,
					"slug":    p.GetString("slug"),
					"name":    p.GetString("name"),
					"address": p.GetString("address"),
					"city":    p.GetString("city"),
				})
			}

			// Search tags
			tags, _ := se.App.FindRecordsByFilter(
				"tags",
				"status = 'approved' && name ~ {:q}",
				"name",
				limit,
				0,
				dbx.Params{"q": q},
			)
			tagResults := make([]map[string]any, 0, len(tags))
			for _, t := range tags {
				tagResults = append(tagResults, map[string]any{
					"id":    t.Id,
					"name":  t.GetString("name"),
					"color": t.GetString("color"),
				})
			}

			return re.JSON(200, map[string]any{
				"events": eventResults,
				"places": placeResults,
				"tags":   tagResults,
			})
		})

		// Expanded events listing with recurrence support
		se.Router.GET("/api/events/expanded", func(re *core.RequestEvent) error {
			rangeStartStr := re.Request.URL.Query().Get("start")
			rangeEndStr := re.Request.URL.Query().Get("end")
			town := re.Request.URL.Query().Get("town")
			tagIDsStr := re.Request.URL.Query().Get("tags")
			var tagIDs []string
			if tagIDsStr != "" {
				tagIDs = strings.Split(tagIDsStr, ",")
			}
			pageStr := re.Request.URL.Query().Get("page")
			pageSizeStr := re.Request.URL.Query().Get("pageSize")

			page := 1
			if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
				page = p
			}
			pageSize := 20
			if ps, err := strconv.Atoi(pageSizeStr); err == nil && ps > 0 && ps <= 100 {
				pageSize = ps
			}

			now := time.Now().UTC()
			rangeStart := now
			if rangeStartStr != "" {
				if t, err := time.ParseInLocation("2006-01-02", rangeStartStr, cfg.Location); err == nil {
					rangeStart = t
				}
			}
			rangeEnd := now.AddDate(0, 3, 0)
			if rangeEndStr != "" {
				if t, err := time.ParseInLocation("2006-01-02", rangeEndStr, cfg.Location); err == nil {
					rangeEnd = t.AddDate(0, 0, 1).Add(-time.Second)
				}
			}

			rangeStart, rangeEnd = recurrence.ClampRange(now, rangeStart, rangeEnd)
			events, total, err := recurrence.ListExpandedEvents(se.App, rangeStart, rangeEnd, town, tagIDs, page, pageSize)
			if err != nil {
				return re.InternalServerError("Failed to list events", err)
			}

			re.Response.Header().Set("Cache-Control", "public, max-age=60, stale-while-revalidate=30, stale-if-error=3600")
			return re.JSON(200, map[string]any{
				"items":      events,
				"totalItems": total,
				"page":       page,
				"perPage":    pageSize,
			})
		})

		// Upcoming events at a place or with a tag: each event once, at its next date
		se.Router.GET("/api/events/upcoming", func(re *core.RequestEvent) error {
			query := re.Request.URL.Query()
			var filters []string
			params := dbx.Params{}
			if place := query.Get("place"); place != "" {
				filters = append(filters, "place = {:place}")
				params["place"] = place
			}
			if tag := query.Get("tag"); tag != "" {
				filters = append(filters, "tags ?~ {:tag}")
				params["tag"] = tag
			}
			if event := query.Get("event"); event != "" {
				filters = append(filters, "id = {:event}")
				params["event"] = event
			}

			page := 1
			if p, err := strconv.Atoi(query.Get("page")); err == nil && p > 0 {
				page = p
			}
			pageSize := 20
			if ps, err := strconv.Atoi(query.Get("pageSize")); err == nil && ps > 0 && ps <= 100 {
				pageSize = ps
			}

			events, total, err := recurrence.ListUpcomingExpanded(se.App, time.Now(), strings.Join(filters, " && "), params, page, pageSize)
			if err != nil {
				return re.InternalServerError("Failed to list events", err)
			}

			re.Response.Header().Set("Cache-Control", "public, max-age=60, stale-while-revalidate=30, stale-if-error=3600")
			return re.JSON(200, map[string]any{
				"items":      events,
				"totalItems": total,
				"page":       page,
				"perPage":    pageSize,
			})
		})

		// Single event by virtual or real ID
		se.Router.GET("/api/events/expanded/{id}", func(re *core.RequestEvent) error {
			id := re.Request.PathValue("id")

			info, err := re.RequestInfo()
			if err != nil {
				return err
			}

			baseID, dateStr, isVirtual := recurrence.ParseVirtualID(id)
			if !isVirtual {
				record, err := access.Event(se.App, info, id)
				if err != nil {
					return re.NotFoundError("Event not found", err)
				}
				return re.JSON(200, recurrence.RecordToExpandedPublic(se.App, record, "", nil))
			}

			record, err := access.Event(se.App, info, baseID)
			if err != nil {
				return re.NotFoundError("Event not found", err)
			}

			occDate, err := time.Parse("20060102", dateStr)
			if err != nil {
				return re.BadRequestError("Invalid date in event ID", err)
			}

			originalStart := record.GetDateTime("start_datetime").Time().In(cfg.Location)
			occStart, err := recurrence.OnDate(record.GetString("recurrence_rule"),
				record.GetString("recurrence_exceptions"), originalStart, occDate, cfg.Location)
			if err != nil {
				return re.NotFoundError(err.Error(), nil)
			}

			originalEnd := record.GetDateTime("end_datetime").Time()
			ve := recurrence.BuildVirtualEvent(baseID, originalStart, originalEnd, occStart)
			return re.JSON(200, recurrence.RecordToExpandedPublic(se.App, record, ve.ID, &ve))
		})

		// Cancel a single occurrence
		se.Router.POST("/api/events/{id}/cancel-occurrence", func(re *core.RequestEvent) error {
			info, _ := re.RequestInfo()
			if info == nil || info.Auth == nil {
				return re.UnauthorizedError("Authentication required", nil)
			}
			role := info.Auth.GetString("role")
			if role != "admin" && role != "editor" {
				return re.ForbiddenError("Insufficient permissions", nil)
			}

			id := re.Request.PathValue("id")
			var body struct {
				Date string `json:"date"`
			}
			if err := re.BindBody(&body); err != nil || body.Date == "" {
				return re.BadRequestError("Missing 'date' field", nil)
			}

			record, err := se.App.FindRecordById("events", id)
			if err != nil {
				return re.NotFoundError("Event not found", err)
			}

			if record.GetString("recurrence_rule") == "" {
				return re.BadRequestError("Event is not recurring", nil)
			}

			exceptions := record.GetString("recurrence_exceptions")
			if exceptions == "" {
				exceptions = body.Date
			} else {
				exceptions = exceptions + "," + body.Date
			}
			record.Set("recurrence_exceptions", exceptions)

			if err := se.App.Save(record); err != nil {
				return re.InternalServerError("Failed to save", err)
			}

			return re.JSON(200, map[string]string{"status": "ok"})
		})

		// Register cron jobs
		cron.Register(se.App, baseURL)

		// Weekly picks newsletter: signup/confirm/unsubscribe routes, open pixel, schedule tick
		newsletter.Register(se, baseURL)
		newsletter.RegisterCron(se.App, baseURL)

		// ActivityPub delivery worker — every 5 minutes
		if err := se.App.Cron().Add("ap-delivery", "*/5 * * * *", background.Tracked(se.App, func() {
			if activitypub.Enabled(se.App) {
				activitypub.ProcessDeliveryQueue(se.App)
			}
		})); err != nil {
			se.App.Logger().Error("cron: failed to register ap-delivery", "error", err)
		}

		// POST /api/ap/test-delivery — send a test Note to a given inbox (superuser/admin only)
		se.Router.POST("/api/ap/test-delivery", func(re *core.RequestEvent) error {
			info, _ := re.RequestInfo()
			if info == nil || info.Auth == nil {
				return re.UnauthorizedError("Authentication required", nil)
			}
			if info.Auth.Collection().Name != "_superusers" {
				role := info.Auth.GetString("role")
				if role != "admin" {
					return re.ForbiddenError("Superuser or admin required", nil)
				}
			}

			if !activitypub.Enabled(se.App) {
				return re.BadRequestError("ActivityPub is not enabled", nil)
			}

			var body struct {
				TargetInbox string `json:"target_inbox"`
			}
			if err := re.BindBody(&body); err != nil || body.TargetInbox == "" {
				return re.BadRequestError("Missing target_inbox", nil)
			}

			// Validate URL to prevent SSRF — must be http or https
			parsed, parseErr := url.Parse(body.TargetInbox)
			if parseErr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				return re.BadRequestError("target_inbox must be a valid http or https URL", nil)
			}

			actor, err := activitypub.GetActor(se.App, baseURL)
			if err != nil {
				return re.InternalServerError("Failed to get actor", err)
			}

			testActivity := activitypub.Activity{
				Context: "https://www.w3.org/ns/activitystreams",
				Type:    "Create",
				ID:      baseURL + "/ap/test/" + time.Now().Format("20060102150405"),
				Actor:   actor.ID,
				To:      []string{"https://www.w3.org/ns/activitystreams#Public"},
				Object: map[string]any{
					"type":    "Note",
					"content": "Test delivery from Gather instance",
				},
			}

			err = activitypub.DeliverActivity(se.App, testActivity, body.TargetInbox)
			if err != nil {
				return re.InternalServerError("Delivery failed: "+err.Error(), err)
			}
			return re.JSON(200, map[string]any{"success": true})
		})

		// POST /api/ap/retry-queue — immediately process all pending queue records (superuser/admin only)
		se.Router.POST("/api/ap/retry-queue", func(re *core.RequestEvent) error {
			info, _ := re.RequestInfo()
			if info == nil || info.Auth == nil {
				return re.UnauthorizedError("Authentication required", nil)
			}
			if info.Auth.Collection().Name != "_superusers" {
				role := info.Auth.GetString("role")
				if role != "admin" {
					return re.ForbiddenError("Superuser or admin required", nil)
				}
			}
			if !activitypub.Enabled(se.App) {
				return re.BadRequestError("ActivityPub is not enabled", nil)
			}
			background.Go(se.App, func() { activitypub.ProcessDeliveryQueue(se.App) })
			return re.JSON(200, map[string]any{"status": "processing"})
		})

		// Register hooks
		// Image conversion must run before event hooks so that AP activities
		// get the converted filename (e.g. .webp) not the original .jpg
		hooks.RegisterUserHooks(se.App)
		hooks.RegisterImageConversionHooks(se.App)
		hooks.RegisterModerationHooks(se.App)
		hooks.RegisterPrivacyHooks(se.App)
		hooks.RegisterTimeZoneHooks(se.App)
		hooks.RegisterEventHooks(se.App, baseURL)
		hooks.RegisterTextHooks(se.App) // before slugs, so slugs come from decoded titles
		hooks.RegisterSlugHooks(se.App)
		hooks.RegisterRecurrenceHooks(se.App)
		hooks.RegisterPlaceSlugHooks(se.App)

		// Defense-in-depth: strip ap_private_key from settings API responses for
		// non-superusers. The field is already marked Hidden in the collection schema
		// (migration 1709300017), but this hook ensures it can never leak even if the
		// Hidden flag is inadvertently toggled via the admin UI.
		stripPrivateKey := func(record *core.Record, requestInfo *core.RequestInfo) {
			if requestInfo == nil || requestInfo.Auth == nil ||
				requestInfo.Auth.Collection().Name != "_superusers" {
				record.Set("ap_private_key", "")
			}
		}
		se.App.OnRecordsListRequest("settings").BindFunc(func(e *core.RecordsListRequestEvent) error {
			info, _ := e.RequestInfo()
			for _, r := range e.Records {
				stripPrivateKey(r, info)
			}
			return e.Next()
		})
		se.App.OnRecordViewRequest("settings").BindFunc(func(e *core.RecordRequestEvent) error {
			info, _ := e.RequestInfo()
			stripPrivateKey(e.Record, info)
			return e.Next()
		})

		// Dev mode: proxy to Vite dev server
		devMode := cfg.Dev
		var viteProxy *httputil.ReverseProxy
		if devMode {
			viteURL, _ := url.Parse("http://localhost:5173")
			viteProxy = httputil.NewSingleHostReverseProxy(viteURL)
			log.Println("Dev mode: proxying frontend to http://localhost:5173")
		}

		// Schema.org Event metadata for bots
		se.Router.GET("/event/{id}", func(re *core.RequestEvent) error {
			userAgent := re.Request.Header.Get("User-Agent")

			// Non-bots get the SPA
			if !seo.IsBot(userAgent) {
				return serveSPA(re)
			}

			id := re.Request.PathValue("id")

			// Try slug lookup first, then fall back to ID (backward compat)
			event, err := se.App.FindFirstRecordByFilter("events", "slug = {:slug}", map[string]any{"slug": id})
			if err != nil {
				event, err = se.App.FindRecordById("events", id)
			}
			if err != nil {
				return re.NotFoundError("", nil)
			}

			// Only serve metadata for published events
			if event.GetString("status") != "published" {
				return re.NotFoundError("", nil)
			}

			// Generate HTML with metadata
			page, err := seo.BuildEventPage(se.App, event, baseURL, time.Now())
			if err != nil {
				log.Println("Failed to generate SEO HTML:", err)
				return re.NotFoundError("", nil)
			}

			// Events that ended more than a week ago stay reachable but drop out of search.
			if page.NoIndex() {
				re.Response.Header().Set("X-Robots-Tag", "noindex, follow")
			}
			re.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
			re.Response.Header().Set("Cache-Control", "no-store")
			return re.Blob(200, "text/html", []byte(seo.RenderEventHTML(page)))
		})

		// Tag page: SSR for bots, 404 if tag doesn't exist or has no upcoming events
		se.Router.GET("/tag/{name}", func(re *core.RequestEvent) error {
			if !seo.IsBot(re.Request.Header.Get("User-Agent")) {
				return serveSPA(re)
			}
			name := re.Request.PathValue("name")
			html, err := seo.GenerateTagHTML(se.App, name, baseURL)
			if err != nil {
				return re.NotFoundError("", nil)
			}
			re.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
			re.Response.Header().Set("Cache-Control", "no-store")
			return re.Blob(200, "text/html", html)
		})

		// Place page: SSR for bots, 404 if place doesn't exist or has no upcoming events.
		// Addressed by slug; the old record-id URLs 301 to the slug for everyone.
		se.Router.GET("/place/{id}", func(re *core.RequestEvent) error {
			place, redirectTo := seo.ResolvePlace(se.App, re.Request.PathValue("id"))
			if redirectTo != "" {
				return re.Redirect(http.StatusMovedPermanently, redirectTo)
			}
			if !seo.IsBot(re.Request.Header.Get("User-Agent")) {
				return serveSPA(re)
			}
			if place == nil {
				return re.NotFoundError("", nil)
			}
			html, err := seo.GeneratePlaceHTML(se.App, place.Id, baseURL)
			if err != nil {
				return re.NotFoundError("", nil)
			}
			re.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
			re.Response.Header().Set("Cache-Control", "no-store")
			return re.Blob(200, "text/html", html)
		})

		// Picks index: SSR for bots
		se.Router.GET("/picks", func(re *core.RequestEvent) error {
			if seo.PicksHidden(se.App) {
				return serveSPA(re) // SPA shows its not-found page
			}
			if !seo.IsBot(re.Request.Header.Get("User-Agent")) {
				return serveSPA(re)
			}
			html, err := seo.GeneratePicksIndexHTML(se.App, baseURL)
			if err != nil {
				return serveSPA(re)
			}
			re.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
			re.Response.Header().Set("Cache-Control", "no-store")
			return re.Blob(200, "text/html", html)
		})

		// Picks post: SSR for bots
		se.Router.GET("/picks/{slug}", func(re *core.RequestEvent) error {
			if seo.PicksHidden(se.App) {
				return serveSPA(re)
			}
			if !seo.IsBot(re.Request.Header.Get("User-Agent")) {
				return serveSPA(re)
			}
			slug := re.Request.PathValue("slug")
			html, err := seo.GeneratePicksHTML(se.App, slug, baseURL)
			if err != nil {
				return re.NotFoundError("", nil)
			}
			// A weekend that is over for more than a week stays reachable but leaves search.
			if seo.PickIsRetired(se.App, slug, time.Now()) {
				re.Response.Header().Set("X-Robots-Tag", "noindex, follow")
			}
			re.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
			re.Response.Header().Set("Cache-Control", "no-store")
			return re.Blob(200, "text/html", html)
		})

		// Home page: SSR for bots, SPA/Vite for humans
		// Use /{$} to match only exact root — GET / conflicts with GET /{path...} in Go 1.22+
		se.Router.GET("/{$}", func(re *core.RequestEvent) error {
			userAgent := re.Request.Header.Get("User-Agent")
			if !seo.IsBot(userAgent) {
				if devMode && viteProxy != nil {
					viteProxy.ServeHTTP(re.Response, re.Request)
					return nil
				}
				return serveHomeSPA(re)
			}

			html, err := seo.GenerateHomeHTML(se.App, baseURL)
			if err != nil {
				log.Println("Failed to generate home SEO HTML:", err)
				return serveSPA(re)
			}

			re.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
			// no-store: prevent CDN from caching bot-specific HTML and serving it to humans
			re.Response.Header().Set("Cache-Control", "no-store")
			return re.Blob(200, "text/html", html)
		})

		// Serve static files, fallback to index.html for SPA routing
		se.Router.GET("/{path...}", func(re *core.RequestEvent) error {
			path := re.Request.PathValue("path")

			// Skip API and admin routes
			if strings.HasPrefix(path, "api/") || strings.HasPrefix(path, "_/") {
				return re.Next()
			}

			// Custom pages: SSR for bots; 404 if no custom page found
			if seo.IsBot(re.Request.Header.Get("User-Agent")) {
				if html, err := seo.GeneratePageHTML(se.App, path, baseURL); err == nil {
					re.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
					re.Response.Header().Set("Cache-Control", "no-store")
					return re.Blob(200, "text/html", html)
				}
				return re.NotFoundError("", nil)
			}

			// Dev mode: proxy to Vite
			if devMode && viteProxy != nil {
				viteProxy.ServeHTTP(re.Response, re.Request)
				return nil
			}

			// Try to serve the file
			f, err := frontend.Open(path)
			if err == nil {
				f.Close()
				// Vite assets have content hashes — safe to cache for 1 year
				if strings.HasPrefix(path, "assets/") {
					re.Response.Header().Set("Cache-Control", "public, max-age=31536000, immutable, stale-if-error=2592000")
				}
				return re.FileFS(frontend, path)
			}

			// Fallback to index.html for SPA
			return serveSPA(re)
		})

		return se.Next()
	})
}
