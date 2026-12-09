package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"crosscopypaste/server/internal/relay"
)

// Config is the server configuration, read from CCOPY_* environment variables.
type Config struct {
	Hosts      []string      // CCOPY_HOSTS: IPs/hostnames devices use to reach the server directly (go into the TLS cert)
	HostsSet   bool          // whether CCOPY_HOSTS was given (otherwise Hosts is just localhost)
	TTL        time.Duration // CCOPY_TTL: how long a clip lives, at most a day
	MaxBytes   int64         // CCOPY_MAX_BYTES: largest accepted clip in bytes
	MaxDevices int           // CCOPY_MAX_DEVICES: how many devices may be added; 0 = no limit
	// MinApps is CCOPY_MIN_APPS: the oldest version of each app the server
	// accepts, like "android=0.4.0,windows=0.4.0"; older ones are told to update.
	MinApps       map[string]string
	Port          int    // CCOPY_PORT: HTTPS port inside the container
	DataDir       string // CCOPY_DATA_DIR: where the CA and server certificate live (never clip data)
	CAConstrained bool   // CCOPY_CA_NAME_CONSTRAINTS: limit a newly generated CA to local names/IPs
}

const (
	defaultTTL      = 10 * time.Minute
	maxTTL          = 24 * time.Hour // apps refuse older clips
	defaultMaxBytes = 1 << 20        // like premium on the Cloud
	maxMaxBytes     = 16 << 20
	defaultMaxDevs  = 24 // like premium on the Cloud
	maxMaxDevs      = 100_000
	defaultPort     = 8443
	defaultDataDir  = "/data"
)

func loadConfig(getenv func(string) string) (*Config, error) {
	c := &Config{
		TTL:           defaultTTL,
		MaxBytes:      defaultMaxBytes,
		MaxDevices:    defaultMaxDevs,
		Port:          defaultPort,
		DataDir:       defaultDataDir,
		CAConstrained: true,
	}
	var errs []error

	c.Hosts = []string{"localhost"}
	if v := strings.TrimSpace(getenv("CCOPY_HOSTS")); v != "" {
		hosts, err := parseHosts(v)
		if err != nil {
			errs = append(errs, err)
		}
		c.Hosts, c.HostsSet = hosts, true
	}

	if v := strings.TrimSpace(getenv("CCOPY_TTL")); v != "" {
		d, err := time.ParseDuration(v)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("CCOPY_TTL=%q is not a duration: use values like 30s, 10m or 2h", v))
		case d < time.Second || d > maxTTL:
			errs = append(errs, fmt.Errorf("CCOPY_TTL=%q must be between 1s and 24h", v))
		default:
			c.TTL = d
		}
	}

	if v := strings.TrimSpace(getenv("CCOPY_MAX_BYTES")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > maxMaxBytes {
			errs = append(errs, fmt.Errorf("CCOPY_MAX_BYTES=%q must be a whole number of bytes between 1 and %d", v, maxMaxBytes))
		} else {
			c.MaxBytes = n
		}
	}

	if v := strings.TrimSpace(getenv("CCOPY_MAX_DEVICES")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > maxMaxDevs {
			errs = append(errs, fmt.Errorf("CCOPY_MAX_DEVICES=%q must be a whole number of devices from 0 (no limit) to %d", v, maxMaxDevs))
		} else {
			c.MaxDevices = n
		}
	}

	if m, err := relay.ParseMinApps(getenv("CCOPY_MIN_APPS")); err != nil {
		errs = append(errs, fmt.Errorf("CCOPY_MIN_APPS: %w", err))
	} else {
		c.MinApps = m
	}

	if v := strings.TrimSpace(getenv("CCOPY_PORT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			errs = append(errs, fmt.Errorf("CCOPY_PORT=%q is not a valid port", v))
		} else {
			c.Port = n
		}
	}

	if v := strings.TrimSpace(getenv("CCOPY_DATA_DIR")); v != "" {
		c.DataDir = v
	}

	if v := strings.TrimSpace(getenv("CCOPY_CA_NAME_CONSTRAINTS")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("CCOPY_CA_NAME_CONSTRAINTS=%q must be true or false", v))
		} else {
			c.CAConstrained = b
		}
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return c, nil
}

// parseHosts parses a comma-separated list of IP addresses and hostnames,
// normalising and de-duplicating them.
func parseHosts(s string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, h := range strings.Split(s, ",") {
		h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
		if h == "" {
			continue
		}
		if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
			h = ip.String()
		} else if !validDNSName(h) {
			return nil, fmt.Errorf("CCOPY_HOSTS: %q is not an IP address or hostname (use plain values like 192.168.1.10,tower.local — no https:// or ports)", h)
		}
		if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("CCOPY_HOSTS has no hosts in it: list the IP address(es) and/or hostname(s) your devices use to reach this server, e.g. 192.168.1.10,tower.local")
	}
	return out, nil
}

func validDNSName(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}
