// Package store keeps the pings in a SQLite file.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the database/sql driver, pure Go
)

const schema = `
CREATE TABLE IF NOT EXISTS pings (
  project     TEXT NOT NULL,
  install_uid TEXT NOT NULL,
  day         TEXT NOT NULL,   -- UTC day of the report's date, YYYY-MM-DD
  received_at TEXT NOT NULL,   -- server clock at reception, RFC 3339, UTC
  ip_hash     TEXT NOT NULL,
  payload     TEXT NOT NULL,   -- the body, compacted
  PRIMARY KEY (project, install_uid, day)
);
CREATE INDEX IF NOT EXISTS pings_ip ON pings (project, day, ip_hash);
`

// ErrTooManyInstalls is returned by SavePing when the IP hash already sent
// its quota of distinct installs for the project and the day.
var ErrTooManyInstalls = errors.New("too many installs from this address")

// uriPath escapes the characters that end the path of a SQLite URI filename.
var uriPath = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

// Store is the SQLite storage of the pings.
type Store struct {
	db *sql.DB
}

// Ping is one row: the report of one install for one day.
type Ping struct {
	Project    string
	InstallUID string
	Day        string // YYYY-MM-DD, UTC
	ReceivedAt time.Time
	IPHash     string
	Payload    string
}

// Open opens the SQLite file in WAL mode and creates the schema when absent.
func Open(ctx context.Context, path string) (*Store, error) {
	// Write transactions take the lock at BEGIN, so that two of them wait for
	// each other (busy_timeout) instead of failing on a lock upgrade.
	dsn := "file:" + uriPath.Replace(path) +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}

	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()

		return nil, fmt.Errorf("create schema in %s: %w", path, err)
	}

	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

// Healthy reports whether the database answers.
func (s *Store) Healthy(ctx context.Context) error {
	var one int

	return s.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

// SavePing stores a ping, replacing the row of the same project, install and
// day. It returns ErrTooManyInstalls, and writes nothing, when the ping's IP
// hash already has maxInstalls distinct installs for this project and day and
// this install is not one of them.
func (s *Store) SavePing(ctx context.Context, ping Ping, maxInstalls int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	var installs, known int

	err = tx.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(install_uid = ?), 0)
		   FROM pings WHERE project = ? AND day = ? AND ip_hash = ?`,
		ping.InstallUID, ping.Project, ping.Day, ping.IPHash).Scan(&installs, &known)
	if err != nil {
		return fmt.Errorf("count installs: %w", err)
	}

	if installs >= maxInstalls && known == 0 {
		return ErrTooManyInstalls
	}

	_, err = tx.ExecContext(ctx,
		`INSERT INTO pings (project, install_uid, day, received_at, ip_hash, payload)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (project, install_uid, day) DO UPDATE SET
		   received_at = excluded.received_at,
		   ip_hash     = excluded.ip_hash,
		   payload     = excluded.payload`,
		ping.Project, ping.InstallUID, ping.Day, formatTime(ping.ReceivedAt), ping.IPHash, ping.Payload)
	if err != nil {
		return fmt.Errorf("insert ping: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

// formatTime is the storage format of received_at: second precision in UTC,
// so that the text sorts in time order.
func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// ErrNotFound is returned when an install has no ping.
var ErrNotFound = errors.New("not found")

// Install is the latest ping of an install, with a summary of its history.
// The times are in the storage format (RFC 3339, UTC).
type Install struct {
	InstallUID  string
	FirstSeenAt string
	LastSeenAt  string // received_at of the latest ping
	Days        int    // number of days with a ping
	Payload     string // the latest ping
}

// DayPing is the ping of an install for one day.
type DayPing struct {
	Day        string
	ReceivedAt string
	Payload    string
}

// History is an install and its most recent pings, newest first.
type History struct {
	FirstSeenAt string
	Days        int
	Pings       []DayPing
}

// LatestPings returns the latest ping (the row with the highest day) of each
// install of the project, when it was received at or after since, most recent
// first. A negative limit means no limit.
func (s *Store) LatestPings(ctx context.Context, project string, since time.Time, limit int) ([]Install, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT p.install_uid, a.first_seen, p.received_at, a.days, p.payload
		   FROM pings p
		   JOIN (SELECT install_uid, MAX(day) AS day, MIN(received_at) AS first_seen, COUNT(*) AS days
		           FROM pings WHERE project = ?1 GROUP BY install_uid) a
		     ON a.install_uid = p.install_uid AND a.day = p.day
		  WHERE p.project = ?1 AND p.received_at >= ?2
		  ORDER BY p.received_at DESC, p.install_uid
		  LIMIT ?3`,
		project, formatTime(since), limit)
	if err != nil {
		return nil, fmt.Errorf("latest pings: %w", err)
	}

	defer func() { _ = rows.Close() }()

	installs := []Install{}

	for rows.Next() {
		var install Install
		if err := rows.Scan(&install.InstallUID, &install.FirstSeenAt, &install.LastSeenAt,
			&install.Days, &install.Payload); err != nil {
			return nil, fmt.Errorf("latest pings: %w", err)
		}

		installs = append(installs, install)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("latest pings: %w", err)
	}

	return installs, nil
}

// InstallHistory returns an install and its maxPings most recent pings. It
// returns ErrNotFound when the install never sent a ping to the project.
func (s *Store) InstallHistory(ctx context.Context, project, installUID string, maxPings int) (History, error) {
	var (
		history   History
		firstSeen sql.NullString
	)

	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*), MIN(received_at) FROM pings WHERE project = ? AND install_uid = ?`,
		project, installUID).Scan(&history.Days, &firstSeen)
	if err != nil {
		return History{}, fmt.Errorf("install history: %w", err)
	}

	if history.Days == 0 {
		return History{}, ErrNotFound
	}

	history.FirstSeenAt = firstSeen.String

	rows, err := s.db.QueryContext(ctx,
		`SELECT day, received_at, payload FROM pings
		  WHERE project = ? AND install_uid = ? ORDER BY day DESC LIMIT ?`,
		project, installUID, maxPings)
	if err != nil {
		return History{}, fmt.Errorf("install history: %w", err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var ping DayPing
		if err := rows.Scan(&ping.Day, &ping.ReceivedAt, &ping.Payload); err != nil {
			return History{}, fmt.Errorf("install history: %w", err)
		}

		history.Pings = append(history.Pings, ping)
	}

	if err := rows.Err(); err != nil {
		return History{}, fmt.Errorf("install history: %w", err)
	}

	return history, nil
}

// DailyInstalls returns the number of installs of the project per day, from
// fromDay (YYYY-MM-DD) on. Days without a ping are absent.
func (s *Store) DailyInstalls(ctx context.Context, project, fromDay string) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT day, COUNT(*) FROM pings WHERE project = ? AND day >= ? GROUP BY day`,
		project, fromDay)
	if err != nil {
		return nil, fmt.Errorf("daily installs: %w", err)
	}

	defer func() { _ = rows.Close() }()

	counts := map[string]int{}

	for rows.Next() {
		var (
			day   string
			count int
		)

		if err := rows.Scan(&day, &count); err != nil {
			return nil, fmt.Errorf("daily installs: %w", err)
		}

		counts[day] = count
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("daily installs: %w", err)
	}

	return counts, nil
}
