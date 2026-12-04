package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

type installsResponse struct {
	Data []struct {
		InstallUID  string         `json:"installUid"`
		FirstSeenAt string         `json:"firstSeenAt"`
		LastSeenAt  string         `json:"lastSeenAt"`
		Days        int            `json:"days"`
		Payload     map[string]any `json:"payload"`
	} `json:"data"`
}

type installResponse struct {
	InstallUID  string `json:"installUid"`
	FirstSeenAt string `json:"firstSeenAt"`
	LastSeenAt  string `json:"lastSeenAt"`
	Days        int    `json:"days"`
	Pings       []struct {
		Day        string         `json:"day"`
		ReceivedAt string         `json:"receivedAt"`
		Payload    map[string]any `json:"payload"`
	} `json:"pings"`
}

// seedInstalls stores, from 2026-11-29 to 2026-12-04 (the clock at the end):
//   - install 1: a ping on 12-02, 12-03 and 12-04 (10:00);
//   - install 2: a ping on 12-04 (10:00, an hour before the end);
//   - install 3: a ping on 11-29 only, out of the default window;
//   - install 4: a ping on 12-04, in another project.
func seedInstalls(t *testing.T) *testEnv {
	t.Helper()

	env := newTestEnv(t)

	env.now = time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	env.seed(testProject, 3, `"version": "old"`)

	env.now = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	env.seed(testProject, 1, `"version": "1"`)
	env.now = time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	env.seed(testProject, 1, `"version": "2"`)
	env.now = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	env.seed(testProject, 1, `"version": "3"`, `"metrics": { "users": 3 }`)

	env.now = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	env.seed(testProject, 2, `"version": "3"`)
	env.seed("dbbat", 4, `"version": "9"`)

	env.now = time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC)

	return env
}

func TestListInstalls(t *testing.T) {
	t.Parallel()

	env := seedInstalls(t)

	var got installsResponse
	env.get("/v1/solidping/installs", &got)

	if len(got.Data) != 2 {
		t.Fatalf("%d installs, want 2 (the active ones of this project): %+v", len(got.Data), got.Data)
	}

	// Most recent first.
	second, first := got.Data[1], got.Data[0]
	if first.InstallUID != uid(2) || second.InstallUID != uid(1) {
		t.Fatalf("order %s, %s: want install 2 (10:00) before install 1 (09:00)", first.InstallUID, second.InstallUID)
	}

	if first.Days != 1 || first.FirstSeenAt != "2026-12-04T10:00:00Z" || first.LastSeenAt != "2026-12-04T10:00:00Z" {
		t.Errorf("install 2: %+v", first)
	}

	// The latest ping of install 1, not an older day, embedded as JSON.
	if second.Days != 3 || second.FirstSeenAt != "2026-12-02T09:00:00Z" || second.LastSeenAt != "2026-12-04T09:00:00Z" {
		t.Errorf("install 1: %+v", second)
	}

	if second.Payload["version"] != "3" || second.Payload["installUid"] != uid(1) ||
		second.Payload["metrics"].(map[string]any)["users"] != float64(3) {
		t.Errorf("install 1 payload: %v", second.Payload)
	}
}

func TestListInstallsActiveWithin(t *testing.T) {
	t.Parallel()

	env := seedInstalls(t)

	tests := []struct {
		query string
		want  []string
	}{
		{"", []string{uid(2), uid(1)}},
		{"?activeWithin=72h", []string{uid(2), uid(1)}},
		{"?activeWithin=90m", []string{uid(2)}}, // install 1 was received 2 hours ago
		{"?activeWithin=1h", []string{uid(2)}},  // exactly at the edge of the window
		{"?activeWithin=59m", []string{}},       // nobody
		{"?activeWithin=240h", []string{uid(2), uid(1), uid(3)}},
		{"?activeWithin=8760h", []string{uid(2), uid(1), uid(3)}},
		{"?limit=1", []string{uid(2)}},
		{"?limit=1000&activeWithin=240h", []string{uid(2), uid(1), uid(3)}},
		{"?limit=2&activeWithin=240h", []string{uid(2), uid(1)}},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			var got installsResponse
			env.get("/v1/solidping/installs"+tt.query, &got)

			uids := []string{}
			for _, install := range got.Data {
				uids = append(uids, install.InstallUID)
			}

			if len(uids) != len(tt.want) {
				t.Fatalf("installs %v, want %v", uids, tt.want)
			}

			for i := range uids {
				if uids[i] != tt.want[i] {
					t.Fatalf("installs %v, want %v", uids, tt.want)
				}
			}
		})
	}

	// An empty list is a JSON array.
	if body := env.getRaw("/v1/solidping/installs?activeWithin=59m").Body.String(); body != `{"data":[]}`+"\n" {
		t.Errorf("empty list: %s", body)
	}
}

func TestListInstallsOtherProject(t *testing.T) {
	t.Parallel()

	env := seedInstalls(t)

	var got installsResponse
	env.get("/v1/dbbat/installs", &got)

	if len(got.Data) != 1 || got.Data[0].InstallUID != uid(4) {
		t.Errorf("installs of the other project: %+v", got.Data)
	}
}

func TestListInstallsInvalidParameters(t *testing.T) {
	t.Parallel()

	env := seedInstalls(t)

	for _, query := range []string{
		"?activeWithin=abc", "?activeWithin=3", "?activeWithin=0", "?activeWithin=-1h", "?activeWithin=8761h",
		"?limit=0", "?limit=-1", "?limit=1001", "?limit=abc", "?limit=1.5",
	} {
		t.Run(query, func(t *testing.T) {
			wantError(t, env.getRaw("/v1/solidping/installs"+query), http.StatusBadRequest, codeValidation)
		})
	}
}

func TestGetInstall(t *testing.T) {
	t.Parallel()

	env := seedInstalls(t)

	var got installResponse
	env.get("/v1/solidping/installs/"+uid(1), &got)

	if got.InstallUID != uid(1) || got.Days != 3 ||
		got.FirstSeenAt != "2026-12-02T09:00:00Z" || got.LastSeenAt != "2026-12-04T09:00:00Z" {
		t.Errorf("install: %+v", got)
	}

	if len(got.Pings) != 3 {
		t.Fatalf("%d pings, want 3", len(got.Pings))
	}

	// Newest first.
	want := []struct{ day, receivedAt, version string }{
		{"2026-12-04", "2026-12-04T09:00:00Z", "3"},
		{"2026-12-03", "2026-12-03T09:30:00Z", "2"},
		{"2026-12-02", "2026-12-02T09:00:00Z", "1"},
	}
	for i, ping := range got.Pings {
		if ping.Day != want[i].day || ping.ReceivedAt != want[i].receivedAt || ping.Payload["version"] != want[i].version {
			t.Errorf("ping %d: %+v, want %+v", i, ping, want[i])
		}
	}

	// An install out of the active window is still there.
	env.get("/v1/solidping/installs/"+uid(3), &got)

	if got.Days != 1 || len(got.Pings) != 1 || got.Pings[0].Day != "2026-11-29" {
		t.Errorf("install 3: %+v", got)
	}
}

func TestGetInstallNotFound(t *testing.T) {
	t.Parallel()

	env := seedInstalls(t)

	wantError(t, env.getRaw("/v1/solidping/installs/"+uid(99)), http.StatusNotFound, codeNotFound)
	// Install 4 belongs to another project.
	wantError(t, env.getRaw("/v1/solidping/installs/"+uid(4)), http.StatusNotFound, codeNotFound)
	wantError(t, env.getRaw("/v1/solidping/installs/not-a-uuid"), http.StatusNotFound, codeNotFound)
}

func TestGetInstallReturnsThe90MostRecentPings(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	start := env.now

	for i := range 95 {
		env.now = start.AddDate(0, 0, i)
		env.seed(testProject, 1)
	}

	var got installResponse
	env.get("/v1/solidping/installs/"+uid(1), &got)

	if got.Days != 95 || len(got.Pings) != 90 {
		t.Fatalf("days %d with %d pings, want 95 days and 90 pings", got.Days, len(got.Pings))
	}

	newest, oldest := start.AddDate(0, 0, 94), start.AddDate(0, 0, 5)
	if got.Pings[0].Day != newest.Format(dayFormat) || got.Pings[89].Day != oldest.Format(dayFormat) {
		t.Errorf("pings from %s to %s, want %s to %s", got.Pings[0].Day, got.Pings[89].Day,
			newest.Format(dayFormat), oldest.Format(dayFormat))
	}

	if got.FirstSeenAt != start.Format(time.RFC3339) || got.LastSeenAt != newest.Format(time.RFC3339) {
		t.Errorf("first seen %s, last seen %s", got.FirstSeenAt, got.LastSeenAt)
	}

	// The payload is embedded as JSON, not as a string.
	var raw struct {
		Pings []struct {
			Payload json.RawMessage `json:"payload"`
		} `json:"pings"`
	}

	env.get("/v1/solidping/installs/"+uid(1), &raw)

	if len(raw.Pings) == 0 || raw.Pings[0].Payload[0] != '{' {
		t.Errorf("payload is not a JSON object: %s", raw.Pings[0].Payload)
	}
}
