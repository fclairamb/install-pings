package api

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

const day = 24 * time.Hour

func TestPingIsStored(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	body := pingBody(uid(1), env.now.Add(-time.Hour),
		`"version": "0.65.0"`, `"context": { "os": "linux" }`, `"metrics": { "users": 3 }`)

	rec := env.post(testProject, body)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d, want 204: %s", rec.Code, rec.Body)
	}

	if rec.Body.Len() != 0 {
		t.Errorf("a 204 has no body, got %q", rec.Body)
	}

	rows := env.rows()
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}

	wantSameJSON(t, rows[0].Payload, body)

	want := pingRow{
		Project:    testProject,
		InstallUID: uid(1),
		Day:        "2026-12-04",
		ReceivedAt: "2026-12-04T10:00:00Z",
		IPHash:     ipHash([]byte(testSecret), "2026-12-04", testIP),
		Payload:    rows[0].Payload,
	}
	if rows[0] != want {
		t.Errorf("row\n got %+v\nwant %+v", rows[0], want)
	}

	if len(rows[0].IPHash) != 64 {
		t.Errorf("ip hash %q is not a hex SHA-256", rows[0].IPHash)
	}
}

func TestPingDatedTwoDaysAgo(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.mustPost(testProject, pingBody(uid(1), env.now.Add(-2*day)))

	rows := env.rows()
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}

	if rows[0].Day != "2026-12-02" || rows[0].ReceivedAt != "2026-12-04T10:00:00Z" {
		t.Errorf("day %s received at %s, want 2026-12-02 and 2026-12-04T10:00:00Z", rows[0].Day, rows[0].ReceivedAt)
	}

	if want := ipHash([]byte(testSecret), "2026-12-02", testIP); rows[0].IPHash != want {
		t.Errorf("the ip hash is not salted with the row's day")
	}
}

func TestPingDayIsTheUTCDayOfItsDate(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	// 2026-12-05 00:30 at +02:00 is 2026-12-04 22:30 UTC: today.
	env.mustPost(testProject, `{"schemaVersion": 1, "installUid": "`+uid(1)+`", "date": "2026-12-05T00:30:00+02:00"}`)

	// 2026-12-04 23:30 at -05:00 is 2026-12-05 04:30 UTC: tomorrow.
	rec := env.post(testProject, `{"schemaVersion": 1, "installUid": "`+uid(2)+`", "date": "2026-12-04T23:30:00-05:00"}`)
	wantError(t, rec, http.StatusBadRequest, codeValidation)

	rows := env.rows()
	if len(rows) != 1 || rows[0].Day != "2026-12-04" || rows[0].InstallUID != uid(1) {
		t.Errorf("rows %+v, want one row for 2026-12-04", rows)
	}
}

func TestPingDateIsRejected(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		body   string
		detail string
	}{
		{"3 days ago", pingBody(uid(1), testNow.Add(-3*day)), "too old"},
		{"tomorrow", pingBody(uid(1), testNow.Add(day)), "future"},
		{"missing date", `{"schemaVersion": 1, "installUid": "` + uid(1) + `"}`, "date"},
		{"malformed date", `{"schemaVersion": 1, "installUid": "` + uid(1) + `", "date": "2026-12-04"}`, "date"},
		{"date is a number", `{"schemaVersion": 1, "installUid": "` + uid(1) + `", "date": 1796378400}`, "date"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv(t)

			body := wantError(t, env.post(testProject, tt.body), http.StatusBadRequest, codeValidation)
			if !strings.Contains(body.Detail, tt.detail) {
				t.Errorf("detail %q does not mention %q", body.Detail, tt.detail)
			}

			if rows := env.rows(); len(rows) != 0 {
				t.Errorf("%d rows written, want none", len(rows))
			}
		})
	}
}

func TestPingReplacesTheRowOfItsDay(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.mustPost(testProject, pingBody(uid(1), env.now, `"metrics": { "users": 3 }`))

	env.now = env.now.Add(2 * time.Hour)
	second := pingBody(uid(1), env.now, `"metrics": { "users": 4 }`)
	env.mustPost(testProject, second)

	rows := env.rows()
	if len(rows) != 1 {
		t.Fatalf("%d rows after a second ping for the same day, want 1", len(rows))
	}

	wantSameJSON(t, rows[0].Payload, second)

	if rows[0].ReceivedAt != "2026-12-04T12:00:00Z" {
		t.Errorf("the row was not replaced: %+v", rows[0])
	}

	env.now = env.now.Add(day)
	env.mustPost(testProject, pingBody(uid(1), env.now))

	rows = env.rows()
	if len(rows) != 2 || rows[0].Day != "2026-12-04" || rows[1].Day != "2026-12-05" {
		t.Errorf("rows %+v, want one for 2026-12-04 and one for 2026-12-05", rows)
	}
}

func TestPingUnknownProject(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	wantError(t, env.post("acme", pingBody(uid(1), env.now)), http.StatusNotFound, codeNotFound)

	if rows := env.rows(); len(rows) != 0 {
		t.Errorf("%d rows written, want none", len(rows))
	}
}

// nested returns a JSON object nested depth levels deep, itself included.
func nested(depth int) string {
	return strings.Repeat(`{"a":`, depth-1) + "{}" + strings.Repeat("}", depth-1)
}

// leaves returns n JSON members with a scalar value.
func leaves(n int) []string {
	members := make([]string, n)
	for i := range members {
		members[i] = fmt.Sprintf(`"k%d": %d`, i, i)
	}

	return members
}

func TestPingValidation(t *testing.T) {
	t.Parallel()

	valid := pingBody(uid(1), testNow)
	// The envelope is 3 leaves and one level.
	padding := func(size int) string { return `"padding": "` + strings.Repeat("a", size) + `"` }

	tests := []struct {
		name   string
		body   string
		status int
		detail string
	}{
		{"not JSON", `schemaVersion=1`, http.StatusBadRequest, "JSON object"},
		{"truncated JSON", valid[:len(valid)-1], http.StatusBadRequest, "JSON object"},
		{"two JSON values", valid + valid, http.StatusBadRequest, "JSON object"},
		{"array body", "[" + valid + "]", http.StatusBadRequest, "JSON object"},
		{"empty body", "", http.StatusBadRequest, "JSON object"},
		{"missing schemaVersion", `{"installUid": "` + uid(1) + `", "date": "2026-12-04T10:00:00Z"}`, http.StatusBadRequest, "schemaVersion"},
		{"schemaVersion 0", strings.Replace(valid, `"schemaVersion": 1`, `"schemaVersion": 0`, 1), http.StatusBadRequest, "schemaVersion"},
		{"schemaVersion 1.5", strings.Replace(valid, `"schemaVersion": 1`, `"schemaVersion": 1.5`, 1), http.StatusBadRequest, "schemaVersion"},
		{"schemaVersion as a string", strings.Replace(valid, `"schemaVersion": 1`, `"schemaVersion": "1"`, 1), http.StatusBadRequest, "schemaVersion"},
		{"bad UUID", pingBody("not-a-uuid", testNow), http.StatusBadRequest, "installUid"},
		{"missing installUid", `{"schemaVersion": 1, "date": "2026-12-04T10:00:00Z"}`, http.StatusBadRequest, "installUid"},
		{"17 KiB body", pingBody(uid(1), testNow, padding(17<<10)), http.StatusRequestEntityTooLarge, "16384"},
		{"201 leaves", pingBody(uid(1), testNow, leaves(198)...), http.StatusBadRequest, "201 values"},
		{"depth 7", pingBody(uid(1), testNow, `"nested": `+nested(6)), http.StatusBadRequest, "7 levels"},
		{"depth 7 through arrays", pingBody(uid(1), testNow, `"nested": [[[[[[1]]]]]]`), http.StatusBadRequest, "7 levels"},
		// What jsonb or the statistics cannot hold.
		{"number over a float64", pingBody(uid(1), testNow, `"metrics": { "users": 1e400 }`), http.StatusBadRequest, "64-bit float"},
		{"number under jsonb's range", pingBody(uid(1), testNow, `"metrics": { "users": 1e-999999 }`), http.StatusBadRequest, "cannot be stored"},
		{"NUL character", pingBody(uid(1), testNow, `"context": { "os": "li\u0000nux" }`), http.StatusBadRequest, "cannot be stored"},
		{"unpaired surrogate", pingBody(uid(1), testNow, `"context": { "os": "\ud800" }`), http.StatusBadRequest, "cannot be stored"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv(t)

			body := wantError(t, env.post(testProject, tt.body), tt.status, codeValidation)
			if !strings.Contains(body.Detail, tt.detail) {
				t.Errorf("detail %q does not mention %q", body.Detail, tt.detail)
			}

			if rows := env.rows(); len(rows) != 0 {
				t.Errorf("%d rows written, want none", len(rows))
			}
		})
	}

	// Positive controls: the same shapes, at the limit, are accepted.
	accepted := map[string]string{
		"body just under 16 KiB": pingBody(uid(1), testNow, padding(15<<10)),
		"200 leaves":             pingBody(uid(1), testNow, leaves(197)...),
		"depth 6":                pingBody(uid(1), testNow, `"nested": `+nested(5)),
		"schemaVersion 2":        strings.Replace(valid, `"schemaVersion": 1`, `"schemaVersion": 2`, 1),
		"upper-case UUID":        pingBody(strings.ToUpper(uid(1)), testNow),
		"largest float64":        pingBody(uid(1), testNow, `"metrics": { "big": 1.7e308, "small": 5e-324, "emoji": "\ud83d\ude00" }`),
	}
	for name, body := range accepted {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t)
			env.mustPost(testProject, body)

			if rows := env.rows(); len(rows) != 1 {
				t.Errorf("%d rows written, want 1", len(rows))
			}
		})
	}
}

func TestPingInstallsPerAddress(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	// One request a minute, to stay clear of the per-minute limit.
	post := func(body string) int {
		env.now = env.now.Add(time.Minute)

		return env.post(testProject, body).Code
	}

	for i := 1; i <= maxInstallsPerIP; i++ {
		if code := post(pingBody(uid(i), env.now)); code != http.StatusNoContent {
			t.Fatalf("install %d answered %d, want 204", i, code)
		}
	}

	env.now = env.now.Add(time.Minute)
	wantError(t, env.post(testProject, pingBody(uid(21), env.now)), http.StatusTooManyRequests, codeRateLimited)

	if rows := env.rows(); len(rows) != maxInstallsPerIP {
		t.Fatalf("%d rows, want %d: the 21st install must not be stored", len(rows), maxInstallsPerIP)
	}

	// The limit is per day: the same install, dated the day before, passes.
	if code := post(pingBody(uid(21), env.now.Add(-day))); code != http.StatusNoContent {
		t.Errorf("the 21st install dated the day before answered %d, want 204", code)
	}

	// An install already counted for this address still passes.
	if code := post(pingBody(uid(7), env.now, `"version": "2"`)); code != http.StatusNoContent {
		t.Errorf("a known install answered %d, want 204", code)
	}

	// The limit is per project and per address.
	env.mustPost("dbbat", pingBody(uid(21), env.now))

	rec := env.do(http.MethodPost, "/v1/"+testProject+"/pings", pingBody(uid(21), env.now), "198.51.100.23")
	if rec.Code != http.StatusNoContent {
		t.Errorf("another address answered %d, want 204", rec.Code)
	}
}

func TestPingRequestsPerMinute(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.now = time.Date(2026, 12, 4, 10, 0, 5, 0, time.UTC)
	body := pingBody(uid(1), env.now)

	for i := 1; i <= maxRequestsPerMinute; i++ {
		// The limit is per address, whatever the project.
		project := testProject
		if i%2 == 0 {
			project = "dbbat"
		}

		if code := env.post(project, body).Code; code != http.StatusNoContent {
			t.Fatalf("request %d answered %d, want 204", i, code)
		}
	}

	env.now = time.Date(2026, 12, 4, 10, 0, 59, 0, time.UTC)
	wantError(t, env.post(testProject, body), http.StatusTooManyRequests, codeRateLimited)

	// Another address is not limited.
	rec := env.do(http.MethodPost, "/v1/"+testProject+"/pings", body, "198.51.100.23")
	if rec.Code != http.StatusNoContent {
		t.Errorf("another address answered %d, want 204", rec.Code)
	}

	// The window is the clock's minute.
	env.now = time.Date(2026, 12, 4, 10, 1, 0, 0, time.UTC)
	env.mustPost(testProject, body)
}

// Requests arriving together from one address must not get past the limit of
// 20 installs: the count and the insert are serialized per address and day.
func TestPingInstallsPerAddressUnderConcurrency(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	// As many new installs as one address may send requests in a minute.
	const requests = maxRequestsPerMinute

	codes := make(chan int, requests)

	var start sync.WaitGroup

	start.Add(1)

	for i := 1; i <= requests; i++ {
		go func() {
			start.Wait()

			codes <- env.post(testProject, pingBody(uid(i), env.now)).Code
		}()
	}

	start.Done()

	counts := map[int]int{}
	for range requests {
		counts[<-codes]++
	}

	if counts[http.StatusNoContent] != maxInstallsPerIP || counts[http.StatusTooManyRequests] != requests-maxInstallsPerIP {
		t.Errorf("answers %v, want %d accepted and %d refused", counts, maxInstallsPerIP, requests-maxInstallsPerIP)
	}

	if rows := env.rows(); len(rows) != maxInstallsPerIP {
		t.Errorf("%d rows, want exactly %d", len(rows), maxInstallsPerIP)
	}
}
