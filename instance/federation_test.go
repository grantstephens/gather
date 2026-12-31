package instance_test

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/grantstephens/gather/instance"
	"github.com/grantstephens/gather/internal/background"
)

func TestActivityPubRoutes(t *testing.T) {
	site := open(t, "Europe/London", "https://example.test")
	save(t, site.App, "ap_followers", map[string]any{
		"actor_url": "https://remote.example/users/secret", "inbox_url": "https://remote.example/inbox",
	})

	code, body := get(site, "/ap/actor/followers")
	if code != http.StatusOK || !strings.Contains(body, `"totalItems":1`) || strings.Contains(body, "secret") {
		t.Errorf("followers: %d %s, want a count only", code, body)
	}
	for _, path := range []string{"/ap/relay/followers", "/ap/relay/outbox"} {
		if code, body := get(site, path); code != http.StatusOK || !strings.Contains(body, "OrderedCollection") {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
	if code, body := get(site, "/ap/nothing/here"); code != http.StatusNotFound {
		t.Errorf("unknown /ap/ path: %d %s", code, body)
	}
}

func TestRateLimits(t *testing.T) {
	site := open(t, "Europe/London", "https://example.test")
	member := save(t, site.App, "users", map[string]any{"email": "member@example.test", "role": "user"})

	for name, c := range map[string]struct {
		path, token string
		allowed     int
	}{
		"signed-in password guesses": {"/api/collections/users/auth-with-password", token(t, member), 10},
		"inbox posts":                {"/ap/inbox", "", 60},
		"email changes":              {"/api/collections/users/request-email-change", token(t, member), 5},
		"verification emails":        {"/api/collections/users/request-verification", "", 5},
		"password resets":            {"/api/collections/users/request-password-reset", "", 10},
	} {
		t.Run(name, func(t *testing.T) {
			for i := range c.allowed + 1 {
				code, _ := do(site, http.MethodPost, c.path, c.token, "application/json",
					strings.NewReader(`{"identity":"a@example.test","password":"wrong-password"}`))
				if limited := code == http.StatusTooManyRequests; limited != (i == c.allowed) {
					t.Fatalf("request %d: status %d", i+1, code)
				}
			}
		})
	}
}

func TestRateLimitsCountAnIPv6NetworkAsOneClient(t *testing.T) {
	for _, header := range []string{"", "X-Client-IP"} {
		site, err := instance.Open(t.TempDir(), instance.Config{Location: time.UTC, Frontend: fstest.MapFS{}, TrustedProxyHeader: header})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = site.Close() })
		guess := func(ip string) int {
			r := httptest.NewRequest(http.MethodPost, "/api/collections/users/auth-with-password",
				strings.NewReader(`{"identity":"a@example.test","password":"wrong-password"}`))
			r.Header.Set("Content-Type", "application/json")
			if header != "" {
				r.Header.Set(header, ip)
			} else {
				r.RemoteAddr = net.JoinHostPort(ip, "1234")
			}
			w := httptest.NewRecorder()
			site.Handler.ServeHTTP(w, r)
			return w.Code
		}
		for i := range 11 {
			code := guess(fmt.Sprintf("2001:db8:1:%x::%x", i, i+1))
			if limited := code == http.StatusTooManyRequests; limited != (i == 10) {
				t.Fatalf("header %q, IPv6 guess %d: status %d", header, i+1, code)
			}
		}
		for i := range 11 {
			for _, format := range []string{"192.0.2.%d", "::ffff:198.51.100.%d"} {
				if code := guess(fmt.Sprintf(format, i+1)); code == http.StatusTooManyRequests {
					t.Fatalf("header %q: separate IPv4 clients share a limit", header)
				}
			}
		}
		if code := guess("2001:db8:2::1"); code == http.StatusTooManyRequests {
			t.Errorf("header %q: another IPv6 network is limited too", header)
		}
	}
}

func TestCloseStopsCronAndCancelsBackgroundWork(t *testing.T) {
	site, err := instance.Open(t.TempDir(), instance.Config{Location: time.UTC, Frontend: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	site.App.Cron().Start()
	var cronRunning, cancelled bool
	background.Go(site.App, func() {
		select {
		case <-background.Context(site.App).Done():
			cancelled = true
		case <-time.After(5 * time.Second):
		}
		cronRunning = site.App.Cron().HasStarted()
	})

	if err := site.Close(); err != nil {
		t.Fatal(err)
	}
	if !cancelled || cronRunning {
		t.Errorf("cancelled = %v, cron running = %v", cancelled, cronRunning)
	}
}

// PocketBase only takes a 32 character key. Any other must not stop the site
// starting, and setting one later must keep what was stored without.
func TestEncryptionKey(t *testing.T) {
	const password = "smtp-secret-password"
	dir := t.TempDir()
	run := func(key string, check func(site *instance.Instance)) {
		t.Helper()
		t.Setenv("PB_ENCRYPTION_KEY", key)
		site, err := instance.Open(dir, instance.Config{Location: time.UTC, Frontend: fstest.MapFS{}})
		if err != nil {
			t.Fatalf("open with a %d character key: %v", len(key), err)
		}
		check(site)
		if err := site.Close(); err != nil {
			t.Fatal(err)
		}
	}
	stored := func(site *instance.Instance) string {
		var row struct {
			Value string `db:"value"`
		}
		if err := site.App.DB().NewQuery("SELECT value FROM _params WHERE id = 'settings'").One(&row); err != nil {
			t.Fatal(err)
		}
		return row.Value
	}

	run(strings.Repeat("k", 64), func(site *instance.Instance) {
		site.App.Settings().SMTP.Password = password
		if err := site.App.Save(site.App.Settings()); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stored(site), password) {
			t.Fatal("expected settings stored unencrypted")
		}
	})
	run(strings.Repeat("k", 32), func(site *instance.Instance) {
		if got := site.App.Settings().SMTP.Password; got != password {
			t.Errorf("password = %q after setting the key", got)
		}
		if strings.Contains(stored(site), password) {
			t.Error("settings are still stored unencrypted")
		}
	})
}
