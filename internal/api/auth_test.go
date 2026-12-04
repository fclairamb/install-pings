package api

import (
	"net/http"
	"testing"
)

var readEndpoints = []string{
	"/v1/solidping/installs",
	"/v1/solidping/installs/" + "8c1f0e0e-5d0b-4e55-9c0a-000000000001",
	"/v1/solidping/stats",
	"/v1/solidping/stats/daily",
}

func TestReadEndpointsRequireTheAdminToken(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.seed(testProject, 1)

	for _, path := range readEndpoints {
		t.Run(path, func(t *testing.T) {
			rec := env.do(http.MethodGet, path, "", testIP)
			wantError(t, rec, http.StatusUnauthorized, codeUnauthorized)

			denied := map[string]string{
				"wrong token":       "Bearer " + testToken + "x",
				"prefix of token":   "Bearer " + testToken[:len(testToken)-1],
				"empty token":       "Bearer ",
				"no scheme":         testToken,
				"basic scheme":      "Basic " + testToken,
				"lower-case scheme": "bearer " + testToken,
			}
			for name, header := range denied {
				rec := env.do(http.MethodGet, path, "", testIP, "Authorization", header)
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s answered %d, want 401", name, rec.Code)
				}
			}

			rec = env.do(http.MethodGet, path, "", testIP, "Authorization", "Bearer "+testToken)
			if rec.Code != http.StatusOK {
				t.Errorf("the right token answered %d, want 200: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestReadEndpointsAreOffWithoutAnAdminToken(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t, func(opts *Options) { opts.AdminToken = "" })
	env.seed(testProject, 1)

	for _, path := range readEndpoints {
		wantError(t, env.do(http.MethodGet, path, "", testIP), http.StatusNotFound, codeNotFound)
		// An empty token must not match the empty configuration.
		wantError(t, env.do(http.MethodGet, path, "", testIP, "Authorization", "Bearer "), http.StatusNotFound, codeNotFound)
	}
}

func TestReadEndpointsUnknownProject(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	for _, path := range []string{"/v1/acme/installs", "/v1/acme/installs/" + uid(1), "/v1/acme/stats", "/v1/acme/stats/daily"} {
		wantError(t, env.getRaw(path), http.StatusNotFound, codeNotFound)
		// Without the token, the answer does not tell whether the project exists.
		wantError(t, env.do(http.MethodGet, path, "", testIP), http.StatusUnauthorized, codeUnauthorized)
	}
}

func TestPostPingNeedsNoToken(t *testing.T) {
	t.Parallel()

	for name, customize := range map[string]func(*Options){
		"token configured": func(*Options) {},
		"no token":         func(opts *Options) { opts.AdminToken = "" },
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, customize)
			env.mustPost(testProject, pingBody(uid(1), env.now))

			if rows := env.rows(); len(rows) != 1 {
				t.Errorf("%d rows, want 1", len(rows))
			}
		})
	}
}
