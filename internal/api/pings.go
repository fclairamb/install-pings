package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/fclairamb/install-pings/internal/store"
)

const (
	dayFormat = "2006-01-02"

	maxBodyBytes     = 16 << 10
	maxLeaves        = 200
	maxDepth         = 6
	maxAgeDays       = 2
	maxInstallsPerIP = 20
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (s *server) postPing(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("project")
	if !s.knownProject(project) {
		writeError(w, http.StatusNotFound, codeNotFound, "Not found", "unknown project")

		return
	}

	now := s.now().UTC()
	ip := clientIP(r, s.trustedProxies)

	if !s.limiter.allow(ipHash(s.ipSecret, now.Format(dayFormat), ip), now) {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "Too many requests",
			fmt.Sprintf("more than %d requests in a minute", maxRequestsPerMinute))

		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, codeValidation, "Payload too large",
				fmt.Sprintf("the body is over %d bytes", maxBodyBytes))

			return
		}

		writeError(w, http.StatusBadRequest, codeValidation, "Validation error", "the body could not be read")

		return
	}

	installUID, day, detail := validatePing(body, now)
	if detail != "" {
		writeError(w, http.StatusBadRequest, codeValidation, "Validation error", detail)

		return
	}

	err = s.store.SavePing(r.Context(), store.Ping{
		Project:    project,
		InstallUID: installUID,
		Day:        day,
		ReceivedAt: now,
		IPHash:     ipHash(s.ipSecret, day, ip),
		Payload:    string(body),
	}, maxInstallsPerIP)
	if errors.Is(err, store.ErrTooManyInstalls) {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "Too many requests",
			fmt.Sprintf("more than %d installs from this address for this day", maxInstallsPerIP))

		return
	}

	if errors.Is(err, store.ErrInvalidPayload) {
		writeError(w, http.StatusBadRequest, codeValidation, "Validation error",
			"the body cannot be stored: it holds a \\u0000, an unpaired surrogate or a number out of range")

		return
	}

	if err != nil {
		s.internalError(w, "save ping", err)

		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// validatePing checks the envelope and the size of a ping received at now.
// It returns the install UID and the UTC day of the report, or the detail of
// the first failed check.
func validatePing(body []byte, now time.Time) (installUID, day, detail string) {
	object, ok := decodeObject(body)
	if !ok {
		return "", "", "the body is not a JSON object"
	}

	version, _ := object["schemaVersion"].(json.Number)
	if n, err := strconv.ParseInt(version.String(), 10, 64); err != nil || n < 1 {
		return "", "", "schemaVersion must be an integer of 1 or more"
	}

	installUID, _ = object["installUid"].(string)
	if !uuidPattern.MatchString(installUID) {
		return "", "", "installUid must be a UUID"
	}

	date, _ := object["date"].(string)

	reported, err := time.Parse(time.RFC3339, date)
	if err != nil {
		return "", "", "date must be an RFC 3339 timestamp"
	}

	day = reported.UTC().Format(dayFormat)
	today := now.Format(dayFormat)

	if day > today {
		return "", "", fmt.Sprintf("date is in the future: its UTC day %s is after today, %s", day, today)
	}

	if day < now.AddDate(0, 0, -maxAgeDays).Format(dayFormat) {
		return "", "", fmt.Sprintf("date is too old: its UTC day %s is more than %d days before today, %s",
			day, maxAgeDays, today)
	}

	leaves, depth := measure(object)
	if leaves > maxLeaves {
		return "", "", fmt.Sprintf("the body has %d values, the limit is %d", leaves, maxLeaves)
	}

	if depth > maxDepth {
		return "", "", fmt.Sprintf("the body is nested %d levels deep, the limit is %d", depth, maxDepth)
	}

	// The statistics read numbers as 64-bit floats. A number that does not fit
	// one would make every later read of the project fail.
	var floats map[string]any
	if err := json.Unmarshal(body, &floats); err != nil {
		return "", "", "a number of the body does not fit a 64-bit float"
	}

	return installUID, day, ""
}

// decodeObject decodes a body made of exactly one JSON object.
func decodeObject(body []byte) (map[string]any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()

	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}

	object, ok := value.(map[string]any)

	return object, ok
}

// measure counts the leaf values (strings, numbers, booleans and nulls) of a
// decoded JSON value and its nesting depth, a flat object being at depth 1.
func measure(value any) (leaves, depth int) {
	var children []any

	switch v := value.(type) {
	case map[string]any:
		for _, child := range v {
			children = append(children, child)
		}
	case []any:
		children = v
	default:
		return 1, 0
	}

	for _, child := range children {
		childLeaves, childDepth := measure(child)
		leaves += childLeaves
		depth = max(depth, childDepth)
	}

	return leaves, depth + 1
}
