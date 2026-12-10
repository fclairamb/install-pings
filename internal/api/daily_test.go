package api

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"testing"
	"time"
)

type dailyResponse struct {
	Data []dailyBody `json:"data"`
}

func TestDailyStats(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	// 11-30: 1 install. 12-01: none. 12-02: 2. 12-03: none. 12-04: 3.
	env.now = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 1)

	env.now = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 1)
	env.seed(testProject, 2)
	env.seed("dbbat", 9) // another project

	env.now = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 1)
	env.seed(testProject, 1) // twice the same day: one install
	env.seed(testProject, 2)
	env.seed(testProject, 3)

	var got dailyResponse
	env.get("/v1/solidping/stats/daily?days=6", &got)

	// Oldest first, today last, gaps filled with 0. No day is 7 days old, so
	// none says how many installs left.
	want := []dailyBody{
		{Day: "2026-11-29", Installs: 0},
		{Day: "2026-11-30", Installs: 1, New: 1},
		{Day: "2026-12-01", Installs: 0},
		{Day: "2026-12-02", Installs: 2, New: 1, Returning: 1},
		{Day: "2026-12-03", Installs: 0},
		{Day: "2026-12-04", Installs: 3, New: 1, Returning: 2},
	}
	if !reflect.DeepEqual(got.Data, want) {
		t.Errorf("daily\n got %+v\nwant %+v", got.Data, want)
	}

	env.get("/v1/solidping/stats/daily?days=1", &got)

	if !reflect.DeepEqual(got.Data, want[5:]) {
		t.Errorf("daily over 1 day: %+v", got.Data)
	}
}

// A ping counts for the day of its date, not for the day it was received.
func TestDailyStatsUseTheReportDay(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.mustPost(testProject, pingBody(uid(1), env.now.Add(-2*day)))

	var got dailyResponse
	env.get("/v1/solidping/stats/daily?days=3", &got)

	want := []dailyBody{{Day: "2026-12-02", Installs: 1, New: 1}, {Day: "2026-12-03"}, {Day: "2026-12-04"}}
	if !reflect.DeepEqual(got.Data, want) {
		t.Errorf("daily\n got %+v\nwant %+v", got.Data, want)
	}
}

func TestDailyStatsDaysBounds(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.seed(testProject, 1)

	for query, days := range map[string]int{"": 90, "?days=730": 730} {
		var got dailyResponse
		env.get("/v1/solidping/stats/daily"+query, &got)

		if len(got.Data) != days {
			t.Fatalf("%q: %d days, want %d", query, len(got.Data), days)
		}

		first := testNow.AddDate(0, 0, 1-days).Format(dayFormat)
		last := got.Data[days-1]

		if got.Data[0].Day != first || last.Day != "2026-12-04" || last.Installs != 1 {
			t.Errorf("%q: from %s to %+v, want from %s to today with 1 install", query, got.Data[0].Day, last, first)
		}
	}

	for _, days := range []string{"0", "-1", "731", "abc", "1.5"} {
		t.Run(fmt.Sprintf("days=%s", days), func(t *testing.T) {
			wantError(t, env.getRaw("/v1/solidping/stats/daily?days="+days), http.StatusBadRequest, codeValidation)
		})
	}
}

// TestDailyStatsGone: an install is gone on the day of its latest ping, and
// only once that day is 7 days old.
func TestDailyStatsGone(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	// 11-20: installs 1, 2 and 3. 11-26: 2 and 3. 11-28: 3. Today 12-04.
	env.now = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 1)
	env.seed(testProject, 2)
	env.seed(testProject, 3)

	env.now = time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 2)
	env.seed(testProject, 3)

	env.now = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 3)

	env.now = testNow

	var got dailyResponse
	env.get("/v1/solidping/stats/daily?days=15", &got)

	byDay := map[string]dailyBody{}
	for _, day := range got.Data {
		byDay[day.Day] = day
	}

	gone := func(day string) any {
		if byDay[day].Gone == nil {
			return nil
		}

		return *byDay[day].Gone
	}

	for day, want := range map[string]any{
		"2026-11-20": 1,   // install 1, never seen again
		"2026-11-21": 0,   // nobody pinged
		"2026-11-26": 1,   // install 2
		"2026-11-27": 0,   // the last day that is 7 days old
		"2026-11-28": nil, // install 3, but only 6 days ago: not counted yet
		"2026-12-04": nil,
	} {
		if gone(day) != want {
			t.Errorf("gone on %s: %v, want %v", day, gone(day), want)
		}
	}

	if d := byDay["2026-11-26"]; d.Installs != 2 || d.New != 0 || d.Returning != 2 {
		t.Errorf("11-26: %+v, want 2 returning installs", d)
	}
}

func TestDailyStatsByPath(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	env.now = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 1, `"version": "0.65.0"`)
	env.seed(testProject, 2, `"version": "0.65.0"`)

	env.now = testNow
	env.seed(testProject, 1, `"version": "0.66.0"`, `"context": {"runtime": "docker", "cpus": 4}`)
	env.seed(testProject, 2, `"version": "0.65.0"`, `"context": {"runtime": {"nested": true}}`)
	env.seed(testProject, 3)

	var got dailyResponse
	env.get("/v1/solidping/stats/daily?days=2&by=version", &got)

	want := []dailyBody{
		{Day: "2026-12-03", Installs: 2, New: 2, Values: map[string]int{"0.65.0": 2}},
		{Day: "2026-12-04", Installs: 3, New: 1, Returning: 2, Values: map[string]int{"0.65.0": 1, "0.66.0": 1}},
	}
	if !reflect.DeepEqual(got.Data, want) {
		t.Errorf("by version\n got %+v\nwant %+v", got.Data, want)
	}

	// Only leaves are counted: the object under context.runtime is not.
	var runtimes dailyResponse
	env.get("/v1/solidping/stats/daily?days=1&by=context.runtime", &runtimes)

	if values := runtimes.Data[0].Values; !reflect.DeepEqual(values, map[string]int{"docker": 1}) {
		t.Errorf("by context.runtime: %v", values)
	}

	var cpus dailyResponse
	env.get("/v1/solidping/stats/daily?days=1&by=context.cpus", &cpus)

	if values := cpus.Data[0].Values; !reflect.DeepEqual(values, map[string]int{"4": 1}) {
		t.Errorf("by context.cpus: %v", values)
	}

	for _, by := range []string{"a..b", ".a", "a b", "a.b.c.d.e.f.g", "a'b"} {
		t.Run("by="+by, func(t *testing.T) {
			wantError(t, env.getRaw("/v1/solidping/stats/daily?by="+url.QueryEscape(by)),
				http.StatusBadRequest, codeValidation)
		})
	}
}
