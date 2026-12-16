package storage

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	labelPattern = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
	// Some special-use addresses pass IsGlobalUnicast, including provider
	// control planes and IPv6 transition mechanisms that encode IPv4 targets.
	reserved = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("168.63.129.16/32"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
		netip.MustParsePrefix("fd00:ec2::/64"),
	}
	globalV6 = netip.MustParsePrefix("2000::/3")
)

func allowedIP(ip netip.Addr, trusted bool) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.Zone() != "" {
		return false
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	if ip.IsPrivate() {
		return trusted
	}
	if ip.Is6() && !globalV6.Contains(ip) {
		return false
	}
	return true
}

func validHost(host string, trusted bool) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return allowedIP(ip, trusted)
	}
	if len(host) > 253 || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !labelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

type lookupIP func(context.Context, string, string) ([]netip.Addr, error)

type destination struct {
	host, port string
	trusted    bool
	lookup     lookupIP
}

func endpoint(c Config) (destination, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || strings.TrimSuffix(c.Endpoint, "/") != "https://"+u.Host || strings.HasSuffix(u.Host, ":") {
		return destination{}, errConfig
	}
	host := u.Hostname()
	trusted := slices.Contains(strings.Split(os.Getenv("SURVEYOS_STORAGE_TRUSTED_HOSTS"), ","), host)
	if !validHost(host, trusted) {
		return destination{}, errConfig
	}
	if !c.PathStyle {
		if _, err := netip.ParseAddr(host); err == nil {
			return destination{}, errConfig
		}
		host = c.Bucket + "." + host
		if len(host) > 253 {
			return destination{}, errConfig
		}
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return destination{}, errConfig
	}
	return destination{host, port, trusted, net.DefaultResolver.LookupNetIP}, nil
}

// Resolve on every connection and dial only the checked literal addresses.
// Reject mixed answers. Leave the hostname intact for TLS verification.
func (d destination) dial(ctx context.Context, network, address string) (net.Conn, error) {
	if address != net.JoinHostPort(d.host, d.port) {
		return nil, errStorage
	}
	ips, err := d.lookup(ctx, "ip", d.host)
	if err != nil {
		return nil, errStorage
	}
	for _, ip := range ips {
		if !allowedIP(ip, d.trusted) {
			return nil, errStorage
		}
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), d.port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errStorage
}

func (d destination) client() *http.Client {
	return &http.Client{
		Timeout:       45 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext:            d.dial,
			DisableCompression:     true,
			DisableKeepAlives:      true,
			TLSHandshakeTimeout:    5 * time.Second,
			ResponseHeaderTimeout:  15 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
		},
	}
}
