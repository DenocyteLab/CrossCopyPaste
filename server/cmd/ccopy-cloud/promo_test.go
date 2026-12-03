package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/db"
)

func TestPromoCommand(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("it doesn't run as root")
	}
	dir := t.TempDir()
	run := func(args ...string) (string, error) {
		var out strings.Builder
		err := promo(args, env(map[string]string{"CCOPY_DATA_DIR": dir}), &out)
		return out.String(), err
	}
	if _, err := run("list"); err == nil {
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

	out, err := run("new", "-count", "3", "-note", "friends")
	codes := strings.Fields(out)
	if err != nil || len(codes) != 3 {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := run("new", "-percent", "25", "-until", "2999-01-31"); err != nil {
		t.Fatal(err)
	}
	if err := d.UsePromo(codes[0], acct.ID); err != nil {
		t.Fatal(err)
	}
	if out, err := run("cancel", strings.ToLower(codes[1])); err != nil || !strings.Contains(out, codes[1]) {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := run("cancel", codes[0]); err == nil {
		t.Fatal("it cancelled a used code")
	}
	out, err = run("list")
	if err != nil || strings.Count(out, "\n") != 4 || strings.Contains(out, codes[1]) ||
		!strings.Contains(out, "ann@example.com") || !strings.Contains(out, "friends") || !strings.Contains(out, "25%") || !strings.Contains(out, "2999-01-31") {
		t.Fatalf("%s%v", out, err)
	}
	for _, bad := range [][]string{{}, {"nope"}, {"new", "-percent", "0"}, {"new", "-percent", "101"}, {"new", "-count", "0"}, {"new", "-until", "soon"}, {"new", "-until", "2020-01-01"}, {"new", "extra"}, {"cancel"}, {"cancel", "x"}, {"list", "x"}} {
		if _, err := run(bad...); err == nil {
			t.Errorf("%q worked", bad)
		}
	}
}
