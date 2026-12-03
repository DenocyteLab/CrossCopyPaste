package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func env(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func TestConfigDefaults(t *testing.T) {
	c, err := loadConfig(env(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	if c.TTL != 10*time.Minute || c.MaxBytes != 1<<20 || c.MaxDevices != 24 || c.Port != 8443 || c.DataDir != "/data" || !c.CAConstrained {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if !slices.Equal(c.Hosts, []string{"localhost"}) || c.HostsSet || len(c.Warnings) != 0 {
		t.Fatalf("without CCOPY_HOSTS: %+v", c)
	}
}

func TestConfigOldTokenIsIgnored(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"CCOPY_TOKEN": "0123456789abcdef0123456789abcdef"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "CCOPY_TOKEN is no longer used") {
		t.Fatalf("warnings: %q", c.Warnings)
	}
}

func TestConfigOverrides(t *testing.T) {
	c, err := loadConfig(env(map[string]string{
		"CCOPY_HOSTS":               " Tower.Local. , 192.168.1.10,tower.local, [fd00::1] ",
		"CCOPY_TTL":                 "90s",
		"CCOPY_MAX_BYTES":           "2048",
		"CCOPY_MAX_DEVICES":         "0",
		"CCOPY_PORT":                "9000",
		"CCOPY_DATA_DIR":            "/tmp/x",
		"CCOPY_CA_NAME_CONSTRAINTS": "false",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.Hosts, []string{"tower.local", "192.168.1.10", "fd00::1"}) || !c.HostsSet {
		t.Errorf("hosts = %v", c.Hosts)
	}
	if c.TTL != 90*time.Second || c.MaxBytes != 2048 || c.MaxDevices != 0 || c.Port != 9000 || c.DataDir != "/tmp/x" || c.CAConstrained {
		t.Errorf("overrides not applied: %+v", c)
	}
}

func TestConfigTTLZeroMeansNoExpiry(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"CCOPY_TTL": "0"}))
	if err != nil || c.TTL != 0 {
		t.Fatalf("TTL=0: %v %v", c, err)
	}
}

func TestConfigErrors(t *testing.T) {
	base := map[string]string{"CCOPY_HOSTS": "192.168.1.10"}
	for name, tc := range map[string]struct {
		key, val, want string
	}{
		"empty hosts":     {"CCOPY_HOSTS", " , ", "CCOPY_HOSTS has no hosts"},
		"url as host":     {"CCOPY_HOSTS", "https://tower.local:8443", "not an IP address or hostname"},
		"bad ttl":         {"CCOPY_TTL", "ten minutes", "not a duration"},
		"negative ttl":    {"CCOPY_TTL", "-1m", "must not be negative"},
		"bad max bytes":   {"CCOPY_MAX_BYTES", "1MB", "whole number"},
		"huge max bytes":  {"CCOPY_MAX_BYTES", "999999999", "between 1 and"},
		"bad devices":     {"CCOPY_MAX_DEVICES", "-1", "0 (no limit)"},
		"many devices":    {"CCOPY_MAX_DEVICES", "1e9", "0 (no limit)"},
		"bad port":        {"CCOPY_PORT", "70000", "not a valid port"},
		"bad constraints": {"CCOPY_CA_NAME_CONSTRAINTS", "maybe", "true or false"},
	} {
		t.Run(name, func(t *testing.T) {
			kv := maps(base)
			kv[tc.key] = tc.val
			_, err := loadConfig(env(kv))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func maps(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
