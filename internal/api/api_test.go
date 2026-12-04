package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fclairamb/install-pings/internal/store"
)

const (
	testSecret  = "0123456789abcdef0123456789abcdef"
	testProject = "solidping"
	testIP      = "203.0.113.77"
)

// testNow is the server clock at the start of every test.
var testNow = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

type testEnv struct {
	t       *testing.T
	handler http.Handler
	store   *store.Store
	db      *sql.DB // a second connection, to read what the server wrote
	now     time.Time
	logs    *bytes.Buffer
}

func newTestEnv(t *testing.T, customize ...func(*Options)) *testEnv {
	t.Helper()

	path := filepath.Join(t.TempDir(), "pings.db")

	st, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	t.Cleanup(func() { _ = st.Close() })

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	env := &testEnv{t: t, store: st, db: db, now: testNow, logs: &bytes.Buffer{}}
	opts := Options{
		Store:    st,
		Projects: []string{testProject, "dbbat"},
		IPSecret: testSecret,
		Logger:   slog.New(slog.NewJSONHandler(env.logs, nil)),
		Now:      func() time.Time { return env.now },
	}

	for _, fn := range customize {
		fn(&opts)
	}

	env.handler = New(opts)

	return env
}

func withTrustedProxies(cidrs ...string) func(*Options) {
	return func(opts *Options) {
		for _, cidr := range cidrs {
			opts.TrustedProxies = append(opts.TrustedProxies, netip.MustParsePrefix(cidr))
		}
	}
}

// do sends a request from ip and returns the response.
func (e *testEnv) do(method, path, body, ip string, headers ...string) *httptest.ResponseRecorder {
	e.t.Helper()

	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	req.RemoteAddr = ip + ":54321"

	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Add(headers[i], headers[i+1])
	}

	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)

	return rec
}

// post sends a ping from testIP.
func (e *testEnv) post(project, body string) *httptest.ResponseRecorder {
	e.t.Helper()

	return e.do(http.MethodPost, "/v1/"+project+"/pings", body, testIP)
}

// mustPost sends a ping from testIP and fails the test unless it is accepted.
func (e *testEnv) mustPost(project, body string) {
	e.t.Helper()

	if rec := e.post(project, body); rec.Code != http.StatusNoContent {
		e.t.Fatalf("ping answered %d, want 204: %s", rec.Code, rec.Body)
	}
}

type pingRow struct {
	Project, InstallUID, Day, ReceivedAt, IPHash, Payload string
}

func (e *testEnv) rows() []pingRow {
	e.t.Helper()

	rows, err := e.db.QueryContext(e.t.Context(),
		`SELECT project, install_uid, day, received_at, ip_hash, payload FROM pings ORDER BY project, install_uid, day`)
	if err != nil {
		e.t.Fatalf("read rows: %v", err)
	}

	defer func() { _ = rows.Close() }()

	var result []pingRow

	for rows.Next() {
		var row pingRow
		if err := rows.Scan(&row.Project, &row.InstallUID, &row.Day, &row.ReceivedAt, &row.IPHash, &row.Payload); err != nil {
			e.t.Fatalf("scan row: %v", err)
		}

		result = append(result, row)
	}

	if err := rows.Err(); err != nil {
		e.t.Fatalf("read rows: %v", err)
	}

	return result
}

// uid returns a deterministic UUID.
func uid(n int) string {
	return fmt.Sprintf("8c1f0e0e-5d0b-4e55-9c0a-%012d", n)
}

// pingBody builds a ping. extra is a list of `"key": value` JSON members.
func pingBody(installUID string, date time.Time, extra ...string) string {
	members := append([]string{
		`"schemaVersion": 1`,
		fmt.Sprintf(`"installUid": %q`, installUID),
		fmt.Sprintf(`"date": %q`, date.Format(time.RFC3339)),
	}, extra...)

	return "{ " + strings.Join(members, ", ") + " }"
}

func compact(t *testing.T, body string) string {
	t.Helper()

	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(body)); err != nil {
		t.Fatalf("compact: %v", err)
	}

	return buf.String()
}

// wantError checks the status and the error shape of a response.
func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) errorBody {
	t.Helper()

	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, rec.Body)
	}

	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("content type %q, want application/json", got)
	}

	var body errorBody

	decoder := json.NewDecoder(rec.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&body); err != nil {
		t.Fatalf("error body: %v", err)
	}

	if body.Code != code || body.Title == "" || body.Detail == "" {
		t.Errorf("error body %+v, want code %s with a title and a detail", body, code)
	}

	return body
}

func TestHealthz(t *testing.T) {
	env := newTestEnv(t)

	rec := env.do(http.MethodGet, "/healthz", "", testIP)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body)
	}

	if err := env.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	wantError(t, env.do(http.MethodGet, "/healthz", "", testIP), http.StatusServiceUnavailable, codeInternal)
}

func TestUnknownEndpoint(t *testing.T) {
	env := newTestEnv(t)

	wantError(t, env.do(http.MethodGet, "/nope", "", testIP), http.StatusNotFound, codeNotFound)
	wantError(t, env.do(http.MethodDelete, "/v1/solidping/pings", "", testIP), http.StatusNotFound, codeNotFound)
}

func TestAccessLog(t *testing.T) {
	env := newTestEnv(t)
	env.mustPost(testProject, pingBody(uid(1), env.now))

	var line map[string]any
	if err := json.Unmarshal(env.logs.Bytes(), &line); err != nil {
		t.Fatalf("log output is not one JSON line: %v: %s", err, env.logs)
	}

	want := map[string]any{
		"method":  "POST",
		"pattern": "POST /v1/{project}/pings",
		"project": testProject,
		"status":  float64(http.StatusNoContent),
	}
	for key, value := range want {
		if line[key] != value {
			t.Errorf("log %s = %v, want %v", key, line[key], value)
		}
	}

	if _, ok := line["duration"]; !ok {
		t.Error("log has no duration")
	}

	if strings.Contains(env.logs.String(), uid(1)) {
		t.Errorf("the install UID is logged: %s", env.logs)
	}
}
