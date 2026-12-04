package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/db"
)

func TestSuspendCommands(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("it doesn't run as root")
	}
	dir := t.TempDir()
	run := func(args ...string) (string, error) {
		var out strings.Builder
		err := suspend(args[0], args[1:], env(map[string]string{"CCOPY_DATA_DIR": dir}), &out)
		return out.String(), err
	}
	if _, err := run("suspend", "ann@example.com"); err == nil {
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

	if out, err := run("suspend", " Ann@Example.com "); err != nil || !strings.Contains(out, "Suspended ann@example.com") {
		t.Fatalf("%q %v", out, err)
	}
	if s, _ := d.Suspended(acct.ID); !s {
		t.Fatal("not suspended")
	}
	if out, err := run("unsuspend", "ann@example.com"); err != nil || !strings.Contains(out, "works again") {
		t.Fatalf("%q %v", out, err)
	}
	if s, _ := d.Suspended(acct.ID); s {
		t.Fatal("still suspended")
	}
	if _, err := run("suspend", "nobody@example.com"); err == nil || !strings.Contains(err.Error(), "no account") {
		t.Fatalf("suspending an address without an account: %v", err)
	}

	if out, err := run("bar", "ann@example.com"); err != nil || !strings.Contains(out, "Barred") || !strings.Contains(out, "has an account") {
		t.Fatalf("%q %v", out, err)
	}
	if out, err := run("bar", "ben@example.com"); err != nil || strings.Contains(out, "has an account") {
		t.Fatalf("%q %v", out, err)
	}
	if b, _ := d.Barred("ben@example.com"); !b {
		t.Fatal("not barred")
	}
	if out, err := run("unbar", "ben@example.com"); err != nil || !strings.Contains(out, "can sign up again") {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := run("unbar", "ben@example.com"); err == nil {
		t.Fatal("unbarred an address that isn't barred")
	}
	for _, bad := range [][]string{{"suspend"}, {"bar", "a@example.com", "b@example.com"}, {"bar", "not an address"}} {
		if _, err := run(bad...); err == nil {
			t.Errorf("%q worked", bad)
		}
	}
}
