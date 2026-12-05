package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/db"
	"crosscopypaste/server/internal/mail"
	"crosscopypaste/server/internal/settings"
)

func TestSettingsCommand(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("it doesn't run as root")
	}
	dir := t.TempDir()
	run := func(args ...string) (string, error) {
		var out strings.Builder
		err := settingsCmd(args, env(map[string]string{"CCOPY_DATA_DIR": dir}), &out)
		return out.String(), err
	}
	if _, err := run(); err == nil {
		t.Fatal("it made a database")
	}
	d, err := db.Open(filepath.Join(dir, db.FileName), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close() // open all along, like the running server's

	if out, err := run("set", "CCOPY_PREMIUM_PRICE", "$3.99"); err != nil || !strings.Contains(out, "within a minute") {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := run("set", "CCOPY_EMAIL_SIGN_IN", "off"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("set", "CCOPY_TTL", "forever"); err == nil || !strings.Contains(err.Error(), "1s to 24h") {
		t.Fatalf("a bad value was taken: %v", err)
	}
	if _, err := run("set", "server_key", "x"); err == nil {
		t.Fatal("changed the server key")
	}
	out, err := run()
	if err != nil || !strings.Contains(out, "$3.99") || !strings.Contains(out, "CCOPY_TTL") || strings.Contains(out, "server_key") {
		t.Fatalf("%s%v", out, err)
	}
	if stored, _ := d.Settings(); stored["CCOPY_PREMIUM_PRICE"] != "$3.99" || stored["CCOPY_EMAIL_SIGN_IN"] != "off" {
		t.Fatalf("%v", stored)
	}
	if _, err := run("unset", "CCOPY_PREMIUM_PRICE"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("unset", "CCOPY_PREMIUM_PRICE"); err == nil {
		t.Fatal("unset what wasn't set")
	}
	for _, bad := range [][]string{{"set", "CCOPY_TTL"}, {"unset"}, {"unset", "CCOPY_NOPE"}, {"nope"}} {
		if _, err := run(bad...); err == nil {
			t.Errorf("%q worked", bad)
		}
	}
}

// The watcher applies the database's settings over the env file's, logs a
// bad value once, and says what changed.
func TestWatcher(t *testing.T) {
	stored := map[string]string{"CCOPY_PREMIUM_PRICE": "$3.99", "CCOPY_TTL": "forever"}
	var got settings.Values
	var logs []string
	w := &watcher{
		stored: func() (map[string]string, error) { return stored, nil },
		getenv: env(map[string]string{"CCOPY_TTL": "2m", "CCOPY_CONTACT": "support@example.com"}),
		apply:  func(v settings.Values) { got = v },
		logf:   func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) },
	}
	w.check()
	if got.Price != "$3.99" || got.TTL != 2*time.Minute || got.Contact != "support@example.com" {
		t.Fatalf("%+v", got)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "CCOPY_TTL") {
		t.Fatalf("logs: %q", logs)
	}
	w.check() // the same bad value isn't logged again
	if len(logs) != 1 {
		t.Fatalf("logs: %q", logs)
	}
	stored = map[string]string{"CCOPY_TTL": "5m", "CCOPY_EMAIL_PASSKEY": "off"}
	w.check()
	if got.Price != "$4.99" || got.TTL != 5*time.Minute || !got.EmailOff[mail.Passkey] {
		t.Fatalf("%+v", got)
	}
	if len(logs) != 2 || !strings.Contains(logs[1], "CCOPY_EMAIL_PASSKEY") || !strings.Contains(logs[1], "CCOPY_PREMIUM_PRICE (removed)") {
		t.Fatalf("logs: %q", logs)
	}
}
