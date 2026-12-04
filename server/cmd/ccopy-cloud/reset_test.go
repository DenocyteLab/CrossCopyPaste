package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/db"
)

func TestResetCommand(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("it doesn't run as root")
	}
	dir := t.TempDir()
	run := func(typed string, args ...string) (string, error) {
		var out strings.Builder
		err := reset(args, env(map[string]string{"CCOPY_DATA_DIR": dir}), strings.NewReader(typed), &out)
		return out.String(), err
	}
	if _, err := run("reset\n"); err == nil {
		t.Fatal("it made a database")
	}
	d, err := db.Open(filepath.Join(dir, db.FileName), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close() // open all along, like the running server's
	acct, err := d.CreateAccount(db.Account{Email: "ann@example.com", KDF: "{}", LoginKey: []byte{1}, WrappedKey: []byte{1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.AddSignedInDevice(acct.ID, "Pixel 9", nil, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddPromo(100, time.Time{}, ""); err != nil {
		t.Fatal(err)
	}
	if err := d.Bar("spam@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSetting("CCOPY_PREMIUM_PRICE", "$3.99"); err != nil {
		t.Fatal(err)
	}
	key, err := d.ServerKey()
	if err != nil {
		t.Fatal(err)
	}
	full := db.Counts{Accounts: 1, Devices: 1, Promos: 1}
	backups := func() []string {
		b, _ := filepath.Glob(filepath.Join(dir, "before-reset-*.db"))
		return b
	}

	for _, typed := range []string{"", "\n", "y\n", "yes\n", "RESET\n"} {
		if _, err := run(typed); err == nil || !strings.Contains(err.Error(), "nothing was deleted") {
			t.Fatalf("typed %q: %v", typed, err)
		}
	}
	if _, err := run("reset\n", "-yes"); err == nil {
		t.Fatal("took an option")
	}
	if c, _ := d.Count(); c != full || len(backups()) != 0 {
		t.Fatalf("after saying no: %+v %v", c, backups())
	}

	out, err := run("reset\n")
	if err != nil || !strings.Contains(out, "accounts:    1") || !strings.Contains(out, "systemctl restart") {
		t.Fatalf("%q %v", out, err)
	}
	if c, _ := d.Count(); c != (db.Counts{}) {
		t.Fatalf("after: %+v", c)
	}
	if barred, _ := d.Barred("spam@example.com"); barred {
		t.Error("a barred address is still barred")
	}
	if s, _ := d.Settings(); s["CCOPY_PREMIUM_PRICE"] != "$3.99" {
		t.Errorf("the settings went too: %v", s)
	}
	if again, _ := d.ServerKey(); string(again) != string(key) {
		t.Error("the server's key changed under the running server")
	}
	// The running server goes on, and the address is free again.
	if _, err := d.CreateAccount(db.Account{Email: "ann@example.com", KDF: "{}", LoginKey: []byte{2}, WrappedKey: []byte{2}}); err != nil {
		t.Fatal(err)
	}

	b := backups()
	if len(b) != 1 || !strings.Contains(out, b[0]) {
		t.Fatalf("backups: %v", b)
	}
	if fi, err := os.Stat(b[0]); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the backup: %v %v", fi.Mode(), err)
	}
	old, err := db.Open(b[0], time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if c, _ := old.Count(); c != full {
		t.Fatalf("in the backup: %+v", c)
	}
}
