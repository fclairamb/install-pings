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
