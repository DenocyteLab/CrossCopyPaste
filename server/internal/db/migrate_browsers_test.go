package db

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Sessions from before browsers were listed go on, each with an ID of its own.
func TestOldSessionsGoOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	old := migrations[:len(migrations)-1]
	for _, m := range old {
		if _, err := raw.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UnixMilli()
	for _, q := range []string{
		`INSERT INTO accounts (id, email, kdf, login_key, wrapped_key, created) VALUES ('a', 'ana@example.com', '{}', x'00', x'00', 0)`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, token := range []string{"one", "two"} {
		if _, err := raw.Exec(`INSERT INTO sessions (hash, account_id, created, used) VALUES (?, 'a', ?, ?)`, hash(token), now, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec(`PRAGMA user_version = ` + strconv.Itoa(len(old))); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	db, err := Open(path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if id, ok := db.Session("one"); !ok || id != "a" {
		t.Fatalf("signed out: %q %v", id, ok)
	}
	l, err := db.Sessions("a", "one")
	if err != nil || len(l) != 2 || !l[0].Current || l[1].Current || l[0].ID == l[1].ID || len(l[0].ID) != 18 || l[0].SignedIn.UnixMilli() != now {
		t.Fatalf("%+v %v", l, err)
	}
}
