// Package safehttp makes requests to URLs that came from outside, without
// letting them reach the server's own network.
package safehttp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// ErrNotPublic is returned for a connection to an address that isn't on the
// public internet.
var ErrNotPublic = errors.New("address is not public")

// Transport refuses to connect to anything but public addresses. The check is
// made on the address being dialled, after DNS, so it also covers redirects and
// names that resolve differently the second time. It ignores HTTP_PROXY, since
// a proxy would do the resolving where this can't see it.
var Transport http.RoundTripper = newTransport()

func newTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: control}).DialContext
	return t
}

func control(_, address string, _ syscall.RawConn) error {
	addr, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if !public(addr.Addr()) {
		return fmt.Errorf("%w: %s", ErrNotPublic, addr.Addr())
	}
	return nil
}

var (
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8")
	// carrier-grade NAT, also used by VPNs and some cloud metadata services
	sharedSpace = netip.MustParsePrefix("100.64.0.0/10")
	// IPv6 addresses that a NAT64 gateway turns into the IPv4 one they end with
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	// NAT64 prefixes a network chooses for itself (RFC 8215)
	localNAT64 = netip.MustParsePrefix("64:ff9b:1::/48")
)

func public(ip netip.Addr) bool {
	// A public address never needs a zone, and a zoned one matches no prefix:
	// "::%lo" reads as global unicast but connects to loopback.
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if nat64.Contains(ip) {
		b := ip.As16()
		ip = netip.AddrFrom4([4]byte(b[12:]))
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !thisNetwork.Contains(ip) && !sharedSpace.Contains(ip) && !localNAT64.Contains(ip)
}
