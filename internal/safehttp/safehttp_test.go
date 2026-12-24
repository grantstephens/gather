package safehttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34":      true,
		"2606:4700::1111":    true,
		"64:ff9b::5db8:d822": true, // NAT64 for a public address
		"127.0.0.1":          false,
		"::1":                false,
		"0.0.0.0":            false,
		"0.1.2.3":            false,
		"10.0.0.1":           false,
		"172.16.0.1":         false,
		"192.168.1.1":        false,
		"169.254.169.254":    false, // cloud metadata
		"100.100.100.200":    false, // cloud metadata, shared space
		"224.0.0.1":          false,
		"255.255.255.255":    false,
		"fe80::1":            false,
		"fc00::1":            false,
		"::ffff:127.0.0.1":   false,
		"64:ff9b::a00:1":     false, // NAT64 for 10.0.0.1
		"64:ff9b:1::a00:1":   false, // local-use NAT64
		"::%lo":              false, // zoned: connects to loopback
		"64:ff9b::a00:1%x":   false,
	} {
		if got := public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("public(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestTransportRefusesLocalServers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("request reached the server")
	}))
	defer srv.Close()

	client := &http.Client{Transport: Transport}
	for _, url := range []string{srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)} {
		resp, err := client.Get(url)
		if err == nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ErrNotPublic) {
			t.Errorf("GET %s: got %v, want ErrNotPublic", url, err)
		}
	}
}
