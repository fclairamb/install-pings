package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	t.Parallel()

	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")}

	tests := []struct {
		name      string
		peer      string
		forwarded []string
		trusted   []netip.Prefix
		want      string
	}{
		{"no proxy configured, header ignored", "203.0.113.77:1234", []string{"198.51.100.23"}, nil, "203.0.113.77"},
		{"untrusted peer, header ignored", "203.0.113.77:1234", []string{"198.51.100.23"}, trusted, "203.0.113.77"},
		{"trusted peer, header used", "10.0.0.1:1234", []string{"198.51.100.23"}, trusted, "198.51.100.23"},
		{"trusted peer, no header", "10.0.0.1:1234", nil, trusted, "10.0.0.1"},
		{"two trusted proxies", "10.0.0.1:1234", []string{"198.51.100.23, 10.0.0.2"}, trusted, "198.51.100.23"},
		{
			"two trusted proxies, forged left-most entry",
			"10.0.0.1:1234", []string{"192.0.2.99, 198.51.100.23, 10.0.0.2"}, trusted, "198.51.100.23",
		},
		{"header on two lines", "10.0.0.1:1234", []string{"192.0.2.99, 198.51.100.23", "10.0.0.2"}, trusted, "198.51.100.23"},
		{"only trusted entries", "10.0.0.1:1234", []string{"10.0.0.3, 10.0.0.2"}, trusted, "10.0.0.3"},
		{"unreadable entry stops the walk", "10.0.0.1:1234", []string{"198.51.100.23, unknown, 10.0.0.2"}, trusted, "10.0.0.2"},
		{"IPv6", "[fd00::1]:1234", []string{"2001:db8::7"}, trusted, "2001:db8::7"},
		{"IPv4-mapped peer", "[::ffff:10.0.0.1]:1234", []string{"198.51.100.23"}, trusted, "198.51.100.23"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/solidping/pings", nil)
			req.RemoteAddr = tt.peer

			for _, value := range tt.forwarded {
				req.Header.Add("X-Forwarded-For", value)
			}

			if got := clientIP(req, tt.trusted); got != tt.want {
				t.Errorf("clientIP = %s, want %s", got, tt.want)
			}
		})
	}
}

// The address behind the hash of a stored row is the one clientIP resolves.
func TestPingUsesTheForwardedAddress(t *testing.T) {
	t.Parallel()

	const proxy, client = "10.0.0.1", "198.51.100.23"

	hashOf := func(t *testing.T, env *testEnv) string {
		t.Helper()

		rec := env.do(http.MethodPost, "/v1/"+testProject+"/pings", pingBody(uid(1), env.now), proxy,
			"X-Forwarded-For", client)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status %d, want 204: %s", rec.Code, rec.Body)
		}

		return env.rows()[0].IPHash
	}

	if got := hashOf(t, newTestEnv(t)); got != ipHash([]byte(testSecret), "2026-12-04", proxy) {
		t.Error("an untrusted peer's X-Forwarded-For was used")
	}

	if got := hashOf(t, newTestEnv(t, withTrustedProxies("10.0.0.0/8"))); got != ipHash([]byte(testSecret), "2026-12-04", client) {
		t.Error("a trusted proxy's X-Forwarded-For was not used")
	}
}
