package api

import (
	"fmt"
	"net/http"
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

	// Oldest first, today last, gaps filled with 0.
	want := []dailyBody{
		{Day: "2026-11-29", Installs: 0},
		{Day: "2026-11-30", Installs: 1},
		{Day: "2026-12-01", Installs: 0},
		{Day: "2026-12-02", Installs: 2},
		{Day: "2026-12-03", Installs: 0},
		{Day: "2026-12-04", Installs: 3},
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

	want := []dailyBody{{Day: "2026-12-02", Installs: 1}, {Day: "2026-12-03"}, {Day: "2026-12-04"}}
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
