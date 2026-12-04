package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
)

// read wraps a read endpoint: it requires the admin token, then a known
// project. The endpoint does not exist when no admin token is configured.
func (s *server) read(next func(w http.ResponseWriter, r *http.Request, project string)) http.HandlerFunc {
	// Hashing first makes the comparison independent of the token's length.
	want := sha256.Sum256([]byte(s.adminToken))

	return func(w http.ResponseWriter, r *http.Request) {
		if s.adminToken == "" {
			writeError(w, http.StatusNotFound, codeNotFound, "Not found", "the read API is off")

			return
		}

		token, isBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		got := sha256.Sum256([]byte(token))

		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 || !isBearer {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, codeUnauthorized, "Unauthorized",
				"a valid Authorization: Bearer token is required")

			return
		}

		project := r.PathValue("project")
		if !s.knownProject(project) {
			writeError(w, http.StatusNotFound, codeNotFound, "Not found", "unknown project")

			return
		}

		next(w, r, project)
	}
}
