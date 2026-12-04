// Package api is the HTTP interface of the server.
package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/fclairamb/install-pings/internal/store"
)

// Error codes of the API.
const (
	codeValidation   = "VALIDATION_ERROR"
	codeNotFound     = "NOT_FOUND"
	codeUnauthorized = "UNAUTHORIZED"
	codeRateLimited  = "RATE_LIMITED"
	codeInternal     = "INTERNAL_ERROR"
)

// Options is what the API needs to run.
type Options struct {
	Store          *store.Store
	Projects       []string
	IPSecret       string
	TrustedProxies []netip.Prefix
	// AdminToken protects the read endpoints. They are off when it is empty.
	AdminToken string
	Logger     *slog.Logger
	// Now is the clock. It defaults to time.Now.
	Now func() time.Time
}

type server struct {
	store          *store.Store
	projects       []string
	ipSecret       []byte
	trustedProxies []netip.Prefix
	adminToken     string
	logger         *slog.Logger
	now            func() time.Time
	limiter        *rateLimiter
}

// New returns the HTTP handler of the server.
func New(opts Options) http.Handler {
	srv := &server{
		store:          opts.Store,
		projects:       opts.Projects,
		ipSecret:       []byte(opts.IPSecret),
		trustedProxies: opts.TrustedProxies,
		adminToken:     opts.AdminToken,
		logger:         opts.Logger,
		now:            opts.Now,
		limiter:        &rateLimiter{},
	}

	if srv.now == nil {
		srv.now = time.Now
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/{project}/pings", srv.postPing)
	mux.HandleFunc("GET /v1/{project}/installs", srv.read(srv.listInstalls))
	mux.HandleFunc("GET /v1/{project}/installs/{uid}", srv.read(srv.getInstall))
	mux.HandleFunc("GET /v1/{project}/stats", srv.read(srv.getStats))
	mux.HandleFunc("GET /v1/{project}/stats/daily", srv.read(srv.getDailyStats))
	mux.HandleFunc("GET /healthz", srv.healthz)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "Not found", "no such endpoint")
	})

	return srv.accessLog(mux)
}

func (s *server) knownProject(project string) bool {
	return slices.Contains(s.projects, project)
}

func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Healthy(r.Context()); err != nil {
		s.logger.Error("health check failed", "error", err)
		writeError(w, http.StatusServiceUnavailable, codeInternal, "Unavailable", "the database does not answer")

		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// internalError logs err and answers 500.
func (s *server) internalError(w http.ResponseWriter, operation string, err error) {
	s.logger.Error("request failed", "operation", operation, "error", err)
	writeError(w, http.StatusInternalServerError, codeInternal,
		"Internal error", "the server could not process the request")
}

type errorBody struct {
	Title  string `json:"title"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

func writeError(w http.ResponseWriter, status int, code, title, detail string) {
	writeJSON(w, status, errorBody{Title: title, Code: code, Detail: detail})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The only possible failure is a closed connection: nothing to report.
	_ = json.NewEncoder(w).Encode(body)
}

type statusRecorder struct {
	http.ResponseWriter

	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}

	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}

	return r.ResponseWriter.Write(b)
}

// accessLog logs one line per request: method, path pattern, project, status
// and duration. Never the address, the install UID, the URL or the body.
func (s *server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}

		defer func() {
			// A panic is recovered here so that net/http does not log it
			// with the peer's address.
			if p := recover(); p != nil {
				s.logger.Error("panic", "error", fmt.Sprint(p))

				if rec.status == 0 {
					writeError(rec, http.StatusInternalServerError, codeInternal,
						"Internal error", "the server could not process the request")
				}
			}

			s.logger.Info("request",
				"method", r.Method,
				"pattern", r.Pattern[strings.IndexByte(r.Pattern, ' ')+1:], // without the method
				"project", r.PathValue("project"),
				"status", rec.status,
				"duration", time.Since(start).String(),
			)
		}()

		next.ServeHTTP(rec, r)
	})
}
