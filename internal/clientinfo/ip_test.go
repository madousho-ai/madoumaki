package clientinfo

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestResolverClientIP(t *testing.T) {
	r := NewResolver([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	cases := []struct {
		name   string
		remote string
		xff    string
		want   string
	}{
		{"rightmost untrusted hop is the client, the forged left part is ignored", "10.0.0.1:5000", "1.1.1.1, 203.0.113.9, 10.0.0.2", "203.0.113.9"},
		{"XFF from an untrusted peer is ignored", "198.51.100.7:5000", "203.0.113.9", "198.51.100.7"},
		{"unparseable XFF falls back to the peer", "10.0.0.1:5000", "1.1.1.1, not-an-ip", "10.0.0.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = c.remote
			req.Header.Set("X-Forwarded-For", c.xff)
			if got := r.ClientIP(req).String(); got != c.want {
				t.Errorf("ClientIP = %s, want %s", got, c.want)
			}
		})
	}
}

func TestBucket(t *testing.T) {
	cases := []struct {
		name string
		addr string
		want string
	}{
		{"IPv6 is bucketed by its /64", "2001:db8:1:2:3:4:5:6", "2001:db8:1:2::/64"},
		{"IPv4-mapped IPv6 is bucketed as the IPv4 address", "::ffff:1.2.3.4", "1.2.3.4"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Bucket(netip.MustParseAddr(c.addr)); got != c.want {
				t.Errorf("Bucket(%s) = %s, want %s", c.addr, got, c.want)
			}
		})
	}
}
