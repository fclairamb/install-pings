// Package store keeps the pings in PostgreSQL.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

const schema = `
CREATE TABLE IF NOT EXISTS pings (
  project     text        NOT NULL,
  install_uid text        NOT NULL,  -- kept as sent
  day         date        NOT NULL,  -- UTC day of the report's date
  received_at timestamptz NOT NULL,  -- server clock at reception
  ip_hash     text        NOT NULL,
  payload     jsonb       NOT NULL,  -- the body
  PRIMARY KEY (project, install_uid, day)
);
CREATE INDEX IF NOT EXISTS pings_ip ON pings (project, day, ip_hash);
`

const (
	maxOpenConns    = 4
	maxIdleConns    = 2
	connMaxLifetime = 30 * time.Minute

	startupTimeout = 30 * time.Second
	healthTimeout  = 2 * time.Second

	// dayFormat is the to_char format of a day.
	dayFormat = "YYYY-MM-DD"
)

var (
	// ErrTooManyInstalls is returned by SavePing when the IP hash already
	// sent its quota of distinct installs for the project and the day.
	ErrTooManyInstalls = errors.New("too many installs from this address")

	// ErrInvalidPayload is returned by SavePing when PostgreSQL refuses the
	// payload as jsonb, e.g. a \u0000 escape or a number it cannot hold.
	ErrInvalidPayload = errors.New("the payload cannot be stored as jsonb")

	// ErrNotFound is returned when an install has no ping.
	ErrNotFound = errors.New("not found")

	// errInvalidURL does not wrap the parser's error: the URL holds a password.
	errInvalidURL = errors.New("not a valid PostgreSQL URL or keyword DSN")
)

// Store is the PostgreSQL storage of the pings.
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
	Payload    string // a JSON object
}

// Install is the latest ping of an install, with a summary of its history.
type Install struct {
	InstallUID  string
	FirstSeenAt time.Time
	LastSeenAt  time.Time // received_at of the latest ping
	Days        int       // number of days with a ping
	Payload     string    // the latest ping
}

// DayPing is the ping of an install for one day.
type DayPing struct {
	Day        string // YYYY-MM-DD
	ReceivedAt time.Time
	Payload    string
}

// History is an install and its most recent pings, newest first.
type History struct {
	FirstSeenAt time.Time
	Days        int
	Pings       []DayPing
}

// Open connects to PostgreSQL (a libpq URL or keyword DSN) and creates the
// schema when absent. Its errors never hold the URL's password.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	config, err := connConfig(databaseURL)
	if err != nil {
		return nil, err
	}

	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxIdleConns)
	db.SetConnMaxLifetime(connMaxLifetime)

	ctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()

	if err := createSchema(ctx, db); err != nil {
		_ = db.Close()

		return nil, fmt.Errorf("create schema: %w", err)
	}

	return &Store{db: db}, nil
}

// connConfig parses the URL with pgx, which also reads the standard libpq
// environment: a URL without a password takes it from PGPASSWORD.
func connConfig(databaseURL string) (*pgx.ConnConfig, error) {
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, errInvalidURL
	}

	return config, nil
}

func createSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	// Two processes starting together would race on CREATE ... IF NOT EXISTS.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('install-pings schema', 0))`); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}

	return tx.Commit()
}

// Close closes the connections.
func (s *Store) Close() error {
	return s.db.Close()
}

// Healthy reports whether the database answers within 2 seconds.
func (s *Store) Healthy(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()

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

	// One request at a time per project, day and IP hash: without the lock,
	// two new installs could both count 19 rows and both be inserted.
	_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		ping.Project+"|"+ping.Day+"|"+ping.IPHash)
	if err != nil {
		return fmt.Errorf("lock: %w", err)
	}

	var installs, known int

	err = tx.QueryRowContext(ctx,
		`SELECT count(*), count(*) FILTER (WHERE install_uid = $1)
		   FROM pings WHERE project = $2 AND day = $3 AND ip_hash = $4`,
		ping.InstallUID, ping.Project, ping.Day, ping.IPHash).Scan(&installs, &known)
	if err != nil {
		return fmt.Errorf("count installs: %w", err)
	}

	if installs >= maxInstalls && known == 0 {
		return ErrTooManyInstalls
	}

	_, err = tx.ExecContext(ctx,
		`INSERT INTO pings (project, install_uid, day, received_at, ip_hash, payload)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (project, install_uid, day) DO UPDATE SET
		   received_at = excluded.received_at,
		   ip_hash     = excluded.ip_hash,
		   payload     = excluded.payload`,
		ping.Project, ping.InstallUID, ping.Day, ping.ReceivedAt.UTC(), ping.IPHash, ping.Payload)
	if err != nil {
		// Every other value of the statement is validated or built by the
		// server, so a data exception (SQLSTATE class 22) is the payload's.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code[:2] == "22" {
			return ErrInvalidPayload
		}

		return fmt.Errorf("insert ping: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

// LatestPings returns the latest ping (the row with the highest day) of each
// install of the project, when it was received at or after since, most recent
// first. A negative limit means no limit.
func (s *Store) LatestPings(ctx context.Context, project string, since time.Time, limit int) ([]Install, error) {
	var maxRows any // NULL: no limit
	if limit >= 0 {
		maxRows = limit
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT l.install_uid, a.first_seen, l.received_at, a.days, l.payload::text
		   FROM (SELECT DISTINCT ON (install_uid) install_uid, received_at, payload
		           FROM pings WHERE project = $1 ORDER BY install_uid, day DESC) l
		   JOIN (SELECT install_uid, min(received_at) AS first_seen, count(*) AS days
		           FROM pings WHERE project = $1 GROUP BY install_uid) a USING (install_uid)
		  WHERE l.received_at >= $2
		  ORDER BY l.received_at DESC, l.install_uid
		  LIMIT $3`,
		project, since.UTC(), maxRows)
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
		firstSeen sql.NullTime
	)

	err := s.db.QueryRowContext(ctx,
		`SELECT count(*), min(received_at) FROM pings WHERE project = $1 AND install_uid = $2`,
		project, installUID).Scan(&history.Days, &firstSeen)
	if err != nil {
		return History{}, fmt.Errorf("install history: %w", err)
	}

	if history.Days == 0 {
		return History{}, ErrNotFound
	}

	history.FirstSeenAt = firstSeen.Time

	rows, err := s.db.QueryContext(ctx,
		`SELECT to_char(day, '`+dayFormat+`'), received_at, payload::text FROM pings
		  WHERE project = $1 AND install_uid = $2 ORDER BY day DESC LIMIT $3`,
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

// Day is the activity of the installs of a project on one day.
type Day struct {
	// Installs sent a ping that day.
	Installs int
	// New sent their first ping ever that day.
	New int
	// Last sent their latest ping that day and none since.
	Last int
}

// DailyActivity returns the activity of the installs of the project per day,
// from fromDay (YYYY-MM-DD) on. Days without a ping are absent.
func (s *Store) DailyActivity(ctx context.Context, project, fromDay string) (map[string]Day, error) {
	rows, err := s.db.QueryContext(ctx,
		`WITH spans AS (
		   SELECT install_uid, min(day) AS first_day, max(day) AS last_day
		     FROM pings WHERE project = $1 GROUP BY install_uid
		 )
		 SELECT to_char(p.day, '`+dayFormat+`'), count(*),
		        count(*) FILTER (WHERE p.day = spans.first_day),
		        count(*) FILTER (WHERE p.day = spans.last_day)
		   FROM pings p JOIN spans USING (install_uid)
		  WHERE p.project = $1 AND p.day >= $2
		  GROUP BY p.day`,
		project, fromDay)
	if err != nil {
		return nil, fmt.Errorf("daily activity: %w", err)
	}

	defer func() { _ = rows.Close() }()

	days := map[string]Day{}

	for rows.Next() {
		var (
			day      string
			activity Day
		)

		if err := rows.Scan(&day, &activity.Installs, &activity.New, &activity.Last); err != nil {
			return nil, fmt.Errorf("daily activity: %w", err)
		}

		days[day] = activity
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("daily activity: %w", err)
	}

	return days, nil
}

// DailyValues counts, per day from fromDay on, the installs by the value at
// path in their payload. Only strings, numbers and booleans are counted, as
// their JSON text without quotes.
func (s *Store) DailyValues(ctx context.Context, project, fromDay string, path []string) (map[string]map[string]int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT to_char(day, '`+dayFormat+`'), payload #>> $3, count(*) FROM pings
		  WHERE project = $1 AND day >= $2
		    AND jsonb_typeof(payload #> $3) IN ('string', 'number', 'boolean')
		  GROUP BY 1, 2`,
		project, fromDay, path)
	if err != nil {
		return nil, fmt.Errorf("daily values: %w", err)
	}

	defer func() { _ = rows.Close() }()

	values := map[string]map[string]int{}

	for rows.Next() {
		var (
			day, value string
			count      int
		)

		if err := rows.Scan(&day, &value, &count); err != nil {
			return nil, fmt.Errorf("daily values: %w", err)
		}

		if values[day] == nil {
			values[day] = map[string]int{}
		}

		values[day][value] = count
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("daily values: %w", err)
	}

	return values, nil
}
