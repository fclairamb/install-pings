package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/fclairamb/install-pings/internal/store"
)

const (
	defaultActiveWithin = 72 * time.Hour
	maxActiveWithin     = 8760 * time.Hour

	defaultInstallsLimit = 100
	maxInstallsLimit     = 1000

	// maxHistoryPings is the number of pings returned with one install.
	maxHistoryPings = 90
)

type installBody struct {
	InstallUID  string          `json:"installUid"`
	FirstSeenAt string          `json:"firstSeenAt"`
	LastSeenAt  string          `json:"lastSeenAt"`
	Days        int             `json:"days"`
	Payload     json.RawMessage `json:"payload"`
}

type installHistoryBody struct {
	InstallUID  string        `json:"installUid"`
	FirstSeenAt string        `json:"firstSeenAt"`
	LastSeenAt  string        `json:"lastSeenAt"`
	Days        int           `json:"days"`
	Pings       []dayPingBody `json:"pings"`
}

type dayPingBody struct {
	Day        string          `json:"day"`
	ReceivedAt string          `json:"receivedAt"`
	Payload    json.RawMessage `json:"payload"`
}

type listBody[T any] struct {
	Data []T `json:"data"`
}

func (s *server) listInstalls(w http.ResponseWriter, r *http.Request, project string) {
	activeWithin, err := activeWithinParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, codeValidation, "Validation error", err.Error())

		return
	}

	limit, err := intParam(r, "limit", defaultInstallsLimit, maxInstallsLimit)
	if err != nil {
		writeError(w, http.StatusBadRequest, codeValidation, "Validation error", err.Error())

		return
	}

	installs, err := s.store.LatestPings(r.Context(), project, s.now().Add(-activeWithin), limit)
	if err != nil {
		s.internalError(w, "list installs", err)

		return
	}

	data := make([]installBody, len(installs))
	for i, install := range installs {
		data[i] = installBody{
			InstallUID:  install.InstallUID,
			FirstSeenAt: formatTime(install.FirstSeenAt),
			LastSeenAt:  formatTime(install.LastSeenAt),
			Days:        install.Days,
			Payload:     json.RawMessage(install.Payload),
		}
	}

	writeJSON(w, http.StatusOK, listBody[installBody]{Data: data})
}

func (s *server) getInstall(w http.ResponseWriter, r *http.Request, project string) {
	installUID := r.PathValue("uid")

	history, err := s.store.InstallHistory(r.Context(), project, installUID, maxHistoryPings)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, codeNotFound, "Not found", "unknown install")

		return
	}

	if err != nil {
		s.internalError(w, "get install", err)

		return
	}

	body := installHistoryBody{
		InstallUID:  installUID,
		FirstSeenAt: formatTime(history.FirstSeenAt),
		LastSeenAt:  formatTime(history.Pings[0].ReceivedAt),
		Days:        history.Days,
		Pings:       make([]dayPingBody, len(history.Pings)),
	}
	for i, ping := range history.Pings {
		body.Pings[i] = dayPingBody{Day: ping.Day, ReceivedAt: formatTime(ping.ReceivedAt), Payload: json.RawMessage(ping.Payload)}
	}

	writeJSON(w, http.StatusOK, body)
}

// formatTime is the format of the times of the API: RFC 3339, in UTC.
func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// activeWithinParam reads the activeWithin query parameter, a Go duration.
func activeWithinParam(r *http.Request) (time.Duration, error) {
	raw := r.URL.Query().Get("activeWithin")
	if raw == "" {
		return defaultActiveWithin, nil
	}

	duration, err := time.ParseDuration(raw)
	if err != nil || duration <= 0 || duration > maxActiveWithin {
		return 0, fmt.Errorf("activeWithin must be a duration such as 72h, %s at most", maxActiveWithin)
	}

	return duration, nil
}

// intParam reads an integer query parameter between 1 and maximum.
func intParam(r *http.Request, name string, fallback, maximum int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return fallback, nil
	}

	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > maximum {
		return 0, fmt.Errorf("%s must be an integer between 1 and %d", name, maximum)
	}

	return value, nil
}
