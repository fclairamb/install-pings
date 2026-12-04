package api

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

type statsResponse struct {
	Project      string                    `json:"project"`
	ActiveWithin string                    `json:"activeWithin"`
	Installs     int                       `json:"installs"`
	Numbers      map[string]numberStats    `json:"numbers"`
	Values       map[string]map[string]int `json:"values"`
}

func TestStats(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	// Nested objects, a root-level string, booleans, an array, a null, and
	// paths missing from some installs.
	env.seed(testProject, 1,
		`"version": "0.65.0"`,
		`"context": { "os": "linux", "dbType": "sqlite" }`,
		`"metrics": { "users": 3, "checksByType": { "http": 10, "tcp": 4 }, "archiveEnabled": false,
		              "tags": ["a", "b", { "c": 1 }], "nothing": null }`)
	env.seed(testProject, 2,
		`"version": "0.65.0"`,
		`"context": { "os": "linux", "dbType": "postgres" }`,
		`"metrics": { "users": 0, "checksByType": { "http": 2 }, "archiveEnabled": true }`)
	env.seed(testProject, 3,
		`"version": "0.64.1"`,
		`"context": { "os": "darwin", "dbType": "sqlite" }`,
		`"metrics": { "users": 12, "checksByType": { "http": 0, "tcp": 1 }, "archiveEnabled": false, "ratio": 0.5 }`)
	// Another project is not counted.
	env.seed("dbbat", 4, `"version": "9"`, `"metrics": { "users": 1000 }`)

	var got statsResponse
	env.get("/v1/solidping/stats", &got)

	// Exact maps: schemaVersion, installUid, date, metrics.tags and
	// metrics.nothing must be absent.
	want := statsResponse{
		Project:      testProject,
		ActiveWithin: "72h0m0s",
		Installs:     3,
		Numbers: map[string]numberStats{
			"metrics.users":             {Installs: 3, NonZero: 2, Sum: 15, Min: 0, Max: 12, Avg: 5, P50: 3, P90: 12},
			"metrics.checksByType.http": {Installs: 3, NonZero: 2, Sum: 12, Min: 0, Max: 10, Avg: 4, P50: 2, P90: 10},
			"metrics.checksByType.tcp":  {Installs: 2, NonZero: 2, Sum: 5, Min: 1, Max: 4, Avg: 2.5, P50: 1, P90: 4},
			"metrics.ratio":             {Installs: 1, NonZero: 1, Sum: 0.5, Min: 0.5, Max: 0.5, Avg: 0.5, P50: 0.5, P90: 0.5},
		},
		Values: map[string]map[string]int{
			"version":                {"0.65.0": 2, "0.64.1": 1},
			"context.os":             {"linux": 2, "darwin": 1},
			"context.dbType":         {"sqlite": 2, "postgres": 1},
			"metrics.archiveEnabled": {"false": 2, "true": 1},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stats\n got %+v\nwant %+v", got, want)
	}
}

// The receiver knows no field name: any shape is aggregated the same way.
func TestStatsOfAnyShape(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.seed(testProject, 1, `"plan": "free"`, `"seats": 2`, `"a": { "b": { "c": { "d": true, "date": "x", "installUid": 7 } } }`)

	var got statsResponse
	env.get("/v1/solidping/stats", &got)

	wantNumbers := map[string]numberStats{
		"seats": {Installs: 1, NonZero: 1, Sum: 2, Min: 2, Max: 2, Avg: 2, P50: 2, P90: 2},
		// Only the envelope fields, at the root, are skipped.
		"a.b.c.installUid": {Installs: 1, NonZero: 1, Sum: 7, Min: 7, Max: 7, Avg: 7, P50: 7, P90: 7},
	}
	wantValues := map[string]map[string]int{
		"plan":       {"free": 1},
		"a.b.c.d":    {"true": 1},
		"a.b.c.date": {"x": 1},
	}

	if !reflect.DeepEqual(got.Numbers, wantNumbers) || !reflect.DeepEqual(got.Values, wantValues) {
		t.Errorf("stats\n got %+v %+v\nwant %+v %+v", got.Numbers, got.Values, wantNumbers, wantValues)
	}
}

func TestStatsPercentiles(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	// 1 to 20, sent out of order.
	for i := 1; i <= 20; i++ {
		env.seed(testProject, i, fmt.Sprintf(`"metrics": { "checks": %d }`, (i*7)%20+1))
	}

	var got statsResponse
	env.get("/v1/solidping/stats", &got)

	want := numberStats{Installs: 20, NonZero: 20, Sum: 210, Min: 1, Max: 20, Avg: 10.5, P50: 10, P90: 18}
	if got.Numbers["metrics.checks"] != want {
		t.Errorf("metrics.checks = %+v, want %+v", got.Numbers["metrics.checks"], want)
	}
}

func TestStatsKeepsThe50MostFrequentValues(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	// 60 distinct values: r00 to r09 from 2 installs each, r10 to r59 from one.
	install := 0

	for i := range 60 {
		for range max(1, 2-i/10) {
			install++
			env.seed(testProject, install, fmt.Sprintf(`"context": { "region": "r%02d", "os": "linux" }`, i))
		}
	}

	var got statsResponse
	env.get("/v1/solidping/stats", &got)

	if got.Installs != 70 {
		t.Fatalf("%d installs, want 70", got.Installs)
	}

	regions := got.Values["context.region"]
	if len(regions) != 51 {
		t.Fatalf("%d values, want 50 and (other): %v", len(regions), regions)
	}

	// The most frequent are kept, ties in alphabetical order.
	for i := range 60 {
		name := fmt.Sprintf("r%02d", i)

		wantCount := 0
		if i < 10 {
			wantCount = 2
		} else if i < 50 {
			wantCount = 1
		}

		if regions[name] != wantCount {
			t.Errorf("%s = %d, want %d", name, regions[name], wantCount)
		}
	}

	if regions["(other)"] != 10 {
		t.Errorf("(other) = %d, want 10", regions["(other)"])
	}

	// A path under the limit has no (other).
	if !reflect.DeepEqual(got.Values["context.os"], map[string]int{"linux": 70}) {
		t.Errorf("context.os = %v", got.Values["context.os"])
	}
}

func TestStatsCountsTheLatestPayloadOnly(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	env.now = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 1, `"version": "old"`, `"metrics": { "users": 100, "gone": 1 }`)

	env.now = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 1, `"version": "new"`, `"metrics": { "users": 1 }`)

	var got statsResponse
	env.get("/v1/solidping/stats", &got)

	want := statsResponse{
		Project:      testProject,
		ActiveWithin: "72h0m0s",
		Installs:     1,
		Numbers: map[string]numberStats{
			"metrics.users": {Installs: 1, NonZero: 1, Sum: 1, Min: 1, Max: 1, Avg: 1, P50: 1, P90: 1},
		},
		Values: map[string]map[string]int{"version": {"new": 1}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stats\n got %+v\nwant %+v", got, want)
	}
}

func TestStatsWithoutActiveInstall(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	const empty = `{"project":"solidping","activeWithin":"72h0m0s","installs":0,"numbers":{},"values":{}}`

	if body := strings.TrimSpace(env.getRaw("/v1/solidping/stats").Body.String()); body != empty {
		t.Errorf("stats of an empty project:\n got %s\nwant %s", body, empty)
	}

	// An install seen 4 days ago is not active in the default window.
	env.now = testNow.Add(-4 * day)
	env.seed(testProject, 1, `"version": "1"`)
	env.now = testNow

	if body := strings.TrimSpace(env.getRaw("/v1/solidping/stats").Body.String()); body != empty {
		t.Errorf("stats without active install:\n got %s\nwant %s", body, empty)
	}

	// Positive control: a wider window counts it.
	var got statsResponse
	env.get("/v1/solidping/stats?activeWithin=120h", &got)

	if got.Installs != 1 || got.ActiveWithin != "120h0m0s" || got.Values["version"]["1"] != 1 {
		t.Errorf("stats over 120h: %+v", got)
	}
}

func TestStatsInvalidParameters(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	for _, query := range []string{"?activeWithin=abc", "?activeWithin=0", "?activeWithin=-72h", "?activeWithin=8761h"} {
		wantError(t, env.getRaw("/v1/solidping/stats"+query), http.StatusBadRequest, codeValidation)
	}
}
