package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestStartupStopsWithoutADatabaseURL(t *testing.T) {
	t.Setenv("PINGS_PROJECTS", "solidping")
	t.Setenv("PINGS_IP_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("PINGS_DATABASE_URL", "")

	err := run(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "PINGS_DATABASE_URL") {
		t.Fatalf("run() = %v, want an error naming PINGS_DATABASE_URL", err)
	}
}

// The URL holds a password: a startup failure must not print it.
func TestStartupErrorDoesNotHoldThePassword(t *testing.T) {
	const password = "5up3r53cr3tpassw0rd"

	t.Setenv("PINGS_PROJECTS", "solidping")
	t.Setenv("PINGS_IP_SECRET", "0123456789abcdef0123456789abcdef")

	for name, url := range map[string]string{
		"unparsable url": "postgres://install_pings:" + password + "@db.acme.com:not-a-port/install_pings",
		// Port 1 of the loopback refuses the connection.
		"unreachable server": "postgres://install_pings:" + password + "@127.0.0.1:1/install_pings?sslmode=disable",
		"unreachable, dsn":   "host=127.0.0.1 port=1 user=install_pings password=" + password + " sslmode=disable",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PINGS_DATABASE_URL", url)

			err := run(slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err == nil || !strings.Contains(err.Error(), "PINGS_DATABASE_URL") {
				t.Fatalf("run() = %v, want an error naming PINGS_DATABASE_URL", err)
			}

			if strings.Contains(err.Error(), password) {
				t.Errorf("the error holds the password: %v", err)
			}
		})
	}
}
