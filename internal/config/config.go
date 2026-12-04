// Package config reads the server configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

const (
	minSecretLength = 32

	envListen         = "PINGS_LISTEN"
	envDatabaseURL    = "PINGS_DATABASE_URL"
	envProjects       = "PINGS_PROJECTS"
	envIPSecret       = "PINGS_IP_SECRET" //nolint:gosec // G101: a variable name, not a credential.
	envTrustedProxies = "PINGS_TRUSTED_PROXIES"
	envAdminToken     = "PINGS_ADMIN_TOKEN" //nolint:gosec // G101: a variable name, not a credential.
)

var projectName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// Config is the server configuration.
type Config struct {
	Listen string
	// DatabaseURL may hold a password: never log it.
	DatabaseURL    string
	Projects       []string
	IPSecret       string
	TrustedProxies []netip.Prefix
	// AdminToken is empty when the read API is off.
	AdminToken string
}

// Load builds the configuration from getenv (os.Getenv in production).
// Every error names the variable at fault.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Listen:      getenv(envListen),
		DatabaseURL: getenv(envDatabaseURL),
		IPSecret:    getenv(envIPSecret),
		AdminToken:  getenv(envAdminToken),
	}

	if cfg.Listen == "" {
		cfg.Listen = ":8080"
	}

	if cfg.DatabaseURL == "" {
		return Config{}, errors.New(envDatabaseURL + " is required")
	}

	var err error

	if cfg.Projects, err = parseProjects(getenv(envProjects)); err != nil {
		return Config{}, err
	}

	if len(cfg.IPSecret) < minSecretLength {
		return Config{}, fmt.Errorf("%s is required and must be at least %d characters", envIPSecret, minSecretLength)
	}

	if cfg.TrustedProxies, err = parsePrefixes(getenv(envTrustedProxies)); err != nil {
		return Config{}, err
	}

	if cfg.AdminToken != "" && len(cfg.AdminToken) < minSecretLength {
		return Config{}, fmt.Errorf("%s must be at least %d characters", envAdminToken, minSecretLength)
	}

	return cfg, nil
}

func parseProjects(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New(envProjects + " is required")
	}

	var projects []string

	for name := range strings.SplitSeq(raw, ",") {
		name = strings.TrimSpace(name)
		if !projectName.MatchString(name) {
			return nil, fmt.Errorf("%s: invalid project name %q, it must match %s", envProjects, name, projectName)
		}

		projects = append(projects, name)
	}

	return projects, nil
}

func parsePrefixes(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}

	var prefixes []netip.Prefix

	for cidr := range strings.SplitSeq(raw, ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(cidr))
		if err != nil {
			return nil, fmt.Errorf("%s: invalid CIDR %q: %w", envTrustedProxies, strings.TrimSpace(cidr), err)
		}

		prefixes = append(prefixes, prefix.Masked())
	}

	return prefixes, nil
}
