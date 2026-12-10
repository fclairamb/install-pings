package api

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// maxValuesPerPath is the number of distinct values kept for one path.
	maxValuesPerPath = 50
	otherValues      = "(other)"

	defaultDailyDays = 90
	maxDailyDays     = 730

	// goneAfterDays is how long an install must stay silent to count as gone.
	goneAfterDays = 7

	maxPathDepth = 6
)

// pathSegment is one key of a dotted path in the by parameter.
var pathSegment = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type statsBody struct {
	Project      string                    `json:"project"`
	ActiveWithin string                    `json:"activeWithin"`
	Installs     int                       `json:"installs"`
	Numbers      map[string]numberStats    `json:"numbers"`
	Values       map[string]map[string]int `json:"values"`
}

// numberStats aggregates a numeric path over the installs where it is present.
type numberStats struct {
	Installs int     `json:"installs"`
	NonZero  int     `json:"nonZero"`
	Sum      float64 `json:"sum"`
	Min      float64 `json:"min"`
	Max      float64 `json:"max"`
	Avg      float64 `json:"avg"`
	P50      float64 `json:"p50"`
	P90      float64 `json:"p90"`
}

// dailyBody is one day. Installs = New + Returning. Gone is set only for the
// days at least goneAfter ago: the installs whose latest ping is that day.
type dailyBody struct {
	Day       string         `json:"day"`
	Installs  int            `json:"installs"`
	New       int            `json:"new"`
	Returning int            `json:"returning"`
	Gone      *int           `json:"gone,omitempty"`
	Values    map[string]int `json:"values,omitempty"`
}

func (s *server) getStats(w http.ResponseWriter, r *http.Request, project string) {
	activeWithin, err := activeWithinParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, codeValidation, "Validation error", err.Error())

		return
	}

	installs, err := s.store.LatestPings(r.Context(), project, s.now().Add(-activeWithin), -1)
	if err != nil {
		s.internalError(w, "stats", err)

		return
	}

	payloads := make([]string, len(installs))
	for i, install := range installs {
		payloads[i] = install.Payload
	}

	numbers, values, err := aggregate(payloads)
	if err != nil {
		s.internalError(w, "stats", err)

		return
	}

	writeJSON(w, http.StatusOK, statsBody{
		Project:      project,
		ActiveWithin: activeWithin.String(),
		Installs:     len(installs),
		Numbers:      numbers,
		Values:       values,
	})
}

func (s *server) getDailyStats(w http.ResponseWriter, r *http.Request, project string) {
	days, err := intParam(r, "days", defaultDailyDays, maxDailyDays)
	if err != nil {
		writeError(w, http.StatusBadRequest, codeValidation, "Validation error", err.Error())

		return
	}

	path, err := pathParam(r, "by")
	if err != nil {
		writeError(w, http.StatusBadRequest, codeValidation, "Validation error", err.Error())

		return
	}

	today := s.now().UTC()
	first := today.AddDate(0, 0, 1-days)
	lastGoneDay := today.AddDate(0, 0, -goneAfterDays).Format(dayFormat)

	activity, err := s.store.DailyActivity(r.Context(), project, first.Format(dayFormat))
	if err != nil {
		s.internalError(w, "daily stats", err)

		return
	}

	var values map[string]map[string]int

	if path != nil {
		if values, err = s.store.DailyValues(r.Context(), project, first.Format(dayFormat), path); err != nil {
			s.internalError(w, "daily stats", err)

			return
		}
	}

	data := make([]dailyBody, days)
	for i := range data {
		day := first.AddDate(0, 0, i).Format(dayFormat)
		counts := activity[day]
		data[i] = dailyBody{
			Day: day, Installs: counts.Installs, New: counts.New, Returning: counts.Installs - counts.New,
		}

		if day <= lastGoneDay {
			gone := counts.Last
			data[i].Gone = &gone
		}

		if path != nil {
			data[i].Values = mostFrequent(values[day])
			if data[i].Values == nil {
				data[i].Values = map[string]int{}
			}
		}
	}

	writeJSON(w, http.StatusOK, listBody[dailyBody]{Data: data})
}

// pathParam reads a dotted payload path (context.runtime), nil when absent.
func pathParam(r *http.Request, name string) ([]string, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return nil, nil
	}

	segments := strings.Split(raw, ".")
	if len(segments) > maxPathDepth {
		return nil, fmt.Errorf("%s must be a dotted path of %d keys at most", name, maxPathDepth)
	}

	for _, segment := range segments {
		if !pathSegment.MatchString(segment) {
			return nil, fmt.Errorf("%s must be a dotted path of letters, digits, _ and -", name)
		}
	}

	return segments, nil
}

// aggregate flattens each payload into dotted paths and aggregates them by
// value type: numbers into statistics, strings and booleans into counts of
// installs per value. It knows no field name but the envelope's.
func aggregate(payloads []string) (map[string]numberStats, map[string]map[string]int, error) {
	series := map[string][]float64{}
	values := map[string]map[string]int{}

	for _, payload := range payloads {
		var object map[string]any
		if err := json.Unmarshal([]byte(payload), &object); err != nil {
			return nil, nil, fmt.Errorf("stored payload: %w", err)
		}

		for _, field := range []string{"schemaVersion", "installUid", "date"} {
			delete(object, field)
		}

		flatten("", object, series, values)
	}

	numbers := make(map[string]numberStats, len(series))
	for path, samples := range series {
		numbers[path] = summarize(samples)
	}

	for path, counts := range values {
		values[path] = mostFrequent(counts)
	}

	return numbers, values, nil
}

// flatten adds the leaves of object to series and values, under their dotted
// path. Arrays and nulls are ignored.
func flatten(prefix string, object map[string]any, series map[string][]float64, values map[string]map[string]int) {
	count := func(path, value string) {
		if values[path] == nil {
			values[path] = map[string]int{}
		}

		values[path][value]++
	}

	for key, value := range object {
		path := prefix + key

		switch v := value.(type) {
		case map[string]any:
			flatten(path+".", v, series, values)
		case float64:
			series[path] = append(series[path], v)
		case string:
			count(path, v)
		case bool:
			count(path, strconv.FormatBool(v))
		}
	}
}

// summarize computes the statistics of a non-empty series. Percentiles use the
// nearest-rank method.
func summarize(samples []float64) numberStats {
	slices.Sort(samples)

	stats := numberStats{
		Installs: len(samples),
		Min:      samples[0],
		Max:      samples[len(samples)-1],
		P50:      samples[(50*len(samples)+99)/100-1],
		P90:      samples[(90*len(samples)+99)/100-1],
	}

	for _, sample := range samples {
		stats.Sum += sample

		if sample != 0 {
			stats.NonZero++
		}
	}

	stats.Avg = stats.Sum / float64(len(samples))

	return stats
}

// mostFrequent keeps the maxValuesPerPath most frequent values and sums the
// rest under otherValues.
func mostFrequent(counts map[string]int) map[string]int {
	if len(counts) <= maxValuesPerPath {
		return counts
	}

	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}

	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
	})

	kept := make(map[string]int, maxValuesPerPath+1)
	for _, name := range names[:maxValuesPerPath] {
		kept[name] = counts[name]
	}

	for _, name := range names[maxValuesPerPath:] {
		kept[otherValues] += counts[name]
	}

	return kept
}
