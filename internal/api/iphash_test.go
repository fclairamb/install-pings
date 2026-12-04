package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestIPHash(t *testing.T) {
	t.Parallel()

	secret := []byte(testSecret)
	hash := ipHash(secret, "2026-12-04", testIP)

	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("2026-12-04|" + testIP))

	if want := hex.EncodeToString(mac.Sum(nil)); hash != want {
		t.Errorf("hash %s, want HMAC-SHA256(secret, day|ip) = %s", hash, want)
	}

	if again := ipHash(secret, "2026-12-04", testIP); again != hash {
		t.Error("the same address and day give two hashes")
	}

	if other := ipHash(secret, "2026-12-05", testIP); other == hash {
		t.Error("another day gives the same hash")
	}

	if other := ipHash(secret, "2026-12-04", "203.0.113.78"); other == hash {
		t.Error("another address gives the same hash")
	}

	if other := ipHash([]byte(strings.Repeat("x", 32)), "2026-12-04", testIP); other == hash {
		t.Error("another secret gives the same hash")
	}
}

// Whatever the outcome of a request, the raw address is neither stored nor
// logged, and the payload is not logged.
func TestAddressAndPayloadAreNeverLogged(t *testing.T) {
	t.Parallel()

	const (
		proxy     = "10.0.0.1"
		forwarded = "198.51.100.23"
		canary    = "canary-payload-value"
	)

	env := newTestEnv(t, withTrustedProxies("10.0.0.0/8"))
	ping := func(n int, date time.Time) string {
		return pingBody(uid(n), date, `"context": { "note": "`+canary+`" }`)
	}

	statuses := map[int]bool{}
	send := func(ip, project, body string, headers ...string) {
		rec := env.do(http.MethodPost, "/v1/"+project+"/pings", body, ip, headers...)
		statuses[rec.Code] = true
	}

	send(testIP, testProject, ping(1, env.now))                              // 204
	send(proxy, testProject, ping(2, env.now), "X-Forwarded-For", forwarded) // 204, forwarded
	send(testIP, "acme", ping(3, env.now))                                   // 404
	send(testIP, testProject, ping(4, env.now.Add(-5*day)))                  // 400
	send(testIP, testProject, `{"note": "`+canary+`"`)                       // 400
	send(testIP, testProject, ping(5, env.now)+strings.Repeat(" ", 17<<10))  // 413
	send(proxy, testProject, "", "X-Forwarded-For", forwarded+", "+testIP)   // 400, forwarded
	env.do(http.MethodGet, "/healthz", "", testIP)

	for i := 0; i <= maxRequestsPerMinute; i++ { // ends in 429
		send(testIP, testProject, ping(1, env.now))
	}

	for _, status := range []int{204, 400, 404, 413, 429} {
		if !statuses[status] {
			t.Fatalf("no request answered %d: the test does not cover it", status)
		}
	}

	// Positive controls: both addresses were hashed into a row, and the
	// requests were logged.
	rows := env.rows()
	if len(rows) != 2 ||
		rows[0].IPHash != ipHash([]byte(testSecret), rows[0].Day, testIP) ||
		rows[1].IPHash != ipHash([]byte(testSecret), rows[1].Day, forwarded) {
		t.Fatalf("rows %+v, want one per address with its hash", rows)
	}

	logs := env.logs.String()
	if strings.Count(logs, `"pattern":"/v1/{project}/pings"`) < 5 {
		t.Fatalf("the requests are not in the log output: %s", logs)
	}

	for _, address := range []string{testIP, forwarded, proxy} {
		if strings.Contains(logs, address) {
			t.Errorf("the address %s is logged", address)
		}

		for _, row := range rows {
			if strings.Contains(strings.Join([]string{row.Project, row.InstallUID, row.Day, row.ReceivedAt, row.IPHash, row.Payload}, " "), address) {
				t.Errorf("the address %s is stored in %+v", address, row)
			}
		}
	}

	for _, secret := range []string{canary, uid(1), uid(2), "note"} {
		if strings.Contains(logs, secret) {
			t.Errorf("%q, a part of a payload, is logged", secret)
		}
	}
}
