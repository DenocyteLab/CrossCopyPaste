package store

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func open(t *testing.T) (*DB, *fakeClock, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), FileName)
	clk := &fakeClock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	db, err := Open(path, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, clk, path
}

func account(t *testing.T, db *DB) Account {
	t.Helper()
	a, err := db.CreateAccount(Account{KDF: `{"type":"secret"}`, LoginKey: bytes.Repeat([]byte{1}, 32), WrappedKey: bytes.Repeat([]byte{2}, 60)})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// device adds a device and sets it up (claimed, and used once).
func device(t *testing.T, db *DB, accountID, name string) (Device, string) {
	t.Helper()
	d, setup, err := db.AddDevice(accountID, name, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	_, token, _, err := db.ClaimDevice(setup, claimA, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AuthenticateDevice(token, "", ""); err != nil {
		t.Fatal("a claimed token didn't work")
	}
	return d, token
}

func TestOpen(t *testing.T) {
	db, _, path := open(t)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the database file: %v %v", info, err)
	}
	if v, err := db.Versions(); err != nil || v["core"] != len(core.Steps) {
		t.Fatalf("versions: %v %v", v, err)
	}
	a := account(t, db)
	db.Close()

	again, err := Open(path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.OnlyAccount(); err != nil || got.ID != a.ID {
		t.Fatalf("after reopening: %+v %v", got, err)
	}
	again.sql.Exec(`UPDATE schema_parts SET version = 99 WHERE name = 'core'`)
	again.Close()
	if _, err := Open(path, time.Now); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Fatalf("opened a database from a newer server: %v", err)
	}
}

// A shared database's file is its group's too.
func TestOpenShared(t *testing.T) {
	old := syscall.Umask(0o007)
	defer syscall.Umask(old)
	path := filepath.Join(t.TempDir(), FileName)
	db, err := OpenShared(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o660 {
		t.Fatalf("the database file: %v %v", info, err)
	}
}

// A part of the schema gets the steps it hasn't had, once.
func TestParts(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	one := Part{Name: "extra", Steps: []string{`CREATE TABLE extra (n INTEGER) STRICT`}}
	db, err := Open(path, nil, one)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	two := Part{Name: "extra", Steps: append(one.Steps, `INSERT INTO extra (n) VALUES (2)`)}
	for range 2 {
		db, err = Open(path, nil, two)
		if err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
	db, _ = Open(path, nil, two)
	defer db.Close()
	var n int
	db.SQL().QueryRow(`SELECT count(*) FROM extra`).Scan(&n)
	if v, _ := db.Versions(); n != 1 || v["extra"] != 2 {
		t.Fatalf("%d rows, versions %v", n, v)
	}
	if _, err := Open(path, nil, one); err == nil {
		t.Fatal("an older server opened it")
	}
}

func TestAccounts(t *testing.T) {
	db, clk, _ := open(t)
	if _, err := db.OnlyAccount(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before setup: %v", err)
	}
	a := account(t, db)
	if got, err := db.OnlyAccount(); err != nil || got.ID != a.ID || got.KDF != `{"type":"secret"}` || len(got.LoginKey) != 32 || len(got.WrappedKey) != 60 || !got.Reports || !got.Created.Equal(clk.now()) {
		t.Fatalf("OnlyAccount: %+v %v", got, err)
	}
	if len(a.ID) != 36 || a.ID[14] != '4' {
		t.Fatalf("not a version 4 UUID: %q", a.ID)
	}
	b := account(t, db)
	if got, err := db.Account(b.ID); err != nil || got.ID != b.ID {
		t.Fatalf("Account: %+v %v", got, err)
	}
	if _, err := db.Account("nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
	if _, err := db.OnlyAccount(); err == nil {
		t.Fatal("OnlyAccount with two accounts")
	}
	if err := db.SetReports(b.ID, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Account(b.ID); got.Reports {
		t.Fatal("reports are still on")
	}
	if err := db.Tx(func(tx *sql.Tx) error { return db.DeleteAccount(tx, b.ID) }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Account(b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted, and still there: %v", err)
	}
}

// A setup code that isn't used takes the wrapped key with it, whoever looks.
func TestPruneDevices(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db)
	used, setup, err := db.AddDevice(a.ID, "Phone", []byte("wrapped"), 100)
	if err != nil {
		t.Fatal(err)
	}
	_, token, _, err := db.ClaimDevice(setup, claimA, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AuthenticateDevice(token, "", ""); err != nil {
		t.Fatal("the device's token doesn't work")
	}
	if _, _, err := db.AddDevice(a.ID, "Tablet", []byte("wrapped"), 100); err != nil {
		t.Fatal(err)
	}
	left := func() (ids []string) {
		t.Helper()
		if err := db.PruneDevices(); err != nil {
			t.Fatal(err)
		}
		rows, err := db.sql.Query(`SELECT id FROM devices`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		return ids
	}
	if got := left(); len(got) != 2 {
		t.Fatalf("before it lapsed: %v", got)
	}
	clk.advance(SetupTTL + time.Second)
	if got := left(); len(got) != 1 || got[0] != used.ID {
		t.Fatalf("after: %v, want only %s", got, used.ID)
	}
}

func TestDeviceLifecycle(t *testing.T) {
	db, clk, path := open(t)
	a := account(t, db)

	d, setup, err := db.AddDevice(a.ID, "Work laptop", []byte("wrapped"), 100)
	if err != nil || !d.Pending() || d.AccountID != a.ID || len(setup) != 43 {
		t.Fatalf("AddDevice: %+v %q %v", d, setup, err)
	}
	if _, err := db.AuthenticateDevice(setup, "", ""); err == nil {
		t.Fatal("a setup token worked as a device token")
	}
	claimed, token, wrapped, err := db.ClaimDevice(setup, claimA, nil, nil)
	if string(wrapped) != "wrapped" {
		t.Fatalf("the setup code's wrapped key: %q", wrapped)
	}
	if err != nil || claimed.ID != d.ID || !claimed.Pending() || len(token) != 43 || token == setup {
		t.Fatalf("ClaimDevice: %+v %q %v", claimed, token, err)
	}
	// Claiming again (the answer got lost) replaces the token; another app
	// can't.
	if _, _, _, err := db.ClaimDevice(setup, []byte("another app's value, 32 bytes.."), nil, nil); !errors.Is(err, ErrClaimedElsewhere) {
		t.Fatalf("another app claimed it: %v", err)
	}
	_, token2, _, err := db.ClaimDevice(setup, claimA, nil, nil)
	if err != nil || token2 == token {
		t.Fatalf("claiming again: %v", err)
	}
	if _, err := db.AuthenticateDevice(token, "", ""); err == nil {
		t.Fatal("the replaced token still works")
	}
	token = token2

	if _, err := db.AuthenticateDevice("not-a-token", "", ""); err == nil {
		t.Fatal("an unknown token worked")
	}
	clk.advance(time.Minute)
	got, err := db.AuthenticateDevice(token, "android/0.2.0", "clips.example.com")
	if err != nil || got.ID != d.ID || got.Pending() || got.App != "android/0.2.0" || got.Host != "clips.example.com" || !got.LastSeen.Equal(clk.now()) {
		t.Fatalf("AuthenticateDevice: %+v %v", got, err)
	}
	if _, _, _, err := db.ClaimDevice(setup, claimA, nil, nil); !errors.Is(err, ErrUnknownSetup) {
		t.Fatalf("the setup code worked again: %v", err)
	}

	db.RecordAction(d.ID, "sent", 42)
	if got, _ := db.Device(a.ID, d.ID); got.LastAction != "sent" || got.LastChars != 42 {
		t.Fatalf("unwritten activity isn't shown: %+v", got)
	}
	if err := db.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RenameDevice(a.ID, d.ID, "Desk PC"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	// Tokens are only stored as hashes.
	for _, f := range Files {
		raw, _ := os.ReadFile(filepath.Join(filepath.Dir(path), f))
		if bytes.Contains(raw, []byte(token)) || bytes.Contains(raw, []byte(setup)) {
			t.Fatalf("a token itself is in %s", f)
		}
	}

	db, err = Open(path, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := db.Devices(a.ID)
	if err != nil || len(list) != 1 || list[0].Name != "Desk PC" || list[0].LastAction != "sent" || list[0].LastChars != 42 ||
		list[0].App != "android/0.2.0" || list[0].Host != "clips.example.com" || !list[0].LastSeen.Equal(clk.now()) {
		t.Fatalf("after reopening: %+v %v", list, err)
	}
	if _, err := db.AuthenticateDevice(token, "", ""); err != nil {
		t.Fatal("the token stopped working after reopening")
	}

	if err := db.RemoveDevice(a.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AuthenticateDevice(token, "", ""); err == nil {
		t.Fatal("a removed device's token still works")
	}
	if err := db.RemoveDevice(a.ID, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removing it again: %v", err)
	}
	db.RecordAction(d.ID, "received", 1) // after removal: changes nothing
	if err := db.Flush(); err != nil {
		t.Fatal(err)
	}
}

func TestUnusedSetupCodeExpires(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db)
	_, setup, _ := db.AddDevice(a.ID, "Phone", nil, 100)
	clk.advance(SetupTTL)
	if _, _, _, err := db.ClaimDevice(setup, claimA, nil, nil); !errors.Is(err, ErrUnknownSetup) {
		t.Fatalf("an expired setup code worked: %v", err)
	}
	if list, _ := db.Devices(a.ID); len(list) != 0 {
		t.Fatalf("an expired device is still listed: %+v", list)
	}

	// Claimed but never used: it lapses too.
	_, setup, _ = db.AddDevice(a.ID, "Phone", nil, 100)
	_, token, _, _ := db.ClaimDevice(setup, claimA, nil, nil)
	clk.advance(SetupTTL)
	if _, err := db.AuthenticateDevice(token, "", ""); err == nil {
		t.Fatal("a token claimed but unused past the setup time worked")
	}

	_, setup, _ = db.AddDevice(a.ID, "Phone", nil, 100)
	clk.advance(SetupTTL - 2*time.Second)
	_, token, _, _ = db.ClaimDevice(setup, claimA, nil, nil)
	clk.advance(time.Second)
	if _, err := db.AuthenticateDevice(token, "", ""); err != nil {
		t.Fatal("a setup code was refused before it expired")
	}
	clk.advance(24 * time.Hour)
	if _, err := db.AuthenticateDevice(token, "", ""); err != nil {
		t.Fatal("a set-up device must keep working")
	}
}

func TestDeviceLimit(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db)
	for i := range 3 {
		if _, _, err := db.AddDevice(a.ID, "d", nil, 3); err != nil {
			t.Fatalf("device %d: %v", i, err)
		}
	}
	if _, _, err := db.AddDevice(a.ID, "one too many", nil, 3); !errors.Is(err, ErrTooManyDevices) {
		t.Fatalf("over the limit: %v", err)
	}
	// Setup codes that lapse free their places.
	clk.advance(SetupTTL)
	if _, _, err := db.AddDevice(a.ID, "d", nil, 3); err != nil {
		t.Fatalf("after the codes lapsed: %v", err)
	}
	// Other accounts have their own limit.
	b := account(t, db)
	if _, _, err := db.AddDevice(b.ID, "d", nil, 1); err != nil {
		t.Fatal(err)
	}
}

func TestAccountsDontShareDevices(t *testing.T) {
	db, _, _ := open(t)
	a, b := account(t, db), account(t, db)
	d, _ := device(t, db, a.ID, "A's phone")
	if _, err := db.Device(b.ID, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("B sees A's device: %v", err)
	}
	if _, err := db.RenameDevice(b.ID, d.ID, "mine now"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("B renamed A's device: %v", err)
	}
	if err := db.RemoveDevice(b.ID, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("B removed A's device: %v", err)
	}
	if list, _ := db.Devices(b.ID); len(list) != 0 {
		t.Fatalf("B's list: %+v", list)
	}
	if list, _ := db.Devices(a.ID); len(list) != 1 || list[0].Name != "A's phone" {
		t.Fatalf("A's list: %+v", list)
	}
}

func TestReplaceKeys(t *testing.T) {
	db, _, _ := open(t)
	a, other := account(t, db), account(t, db)
	_, token := device(t, db, a.ID, "Phone")
	_, otherToken := device(t, db, other.ID, "Theirs")
	mine, _ := db.CreateSession(a.ID, Browser{})
	elsewhere, _ := db.CreateSession(a.ID, Browser{})
	theirs, _ := db.CreateSession(other.ID, Browser{})

	if err := db.ReplaceKeys(a.ID, `{"type":"secret"}`, bytes.Repeat([]byte{9}, 32), bytes.Repeat([]byte{8}, 60), mine); err != nil {
		t.Fatal(err)
	}
	got, _ := db.Account(a.ID)
	if got.LoginKey[0] != 9 || got.WrappedKey[0] != 8 {
		t.Fatalf("keys not replaced: %+v", got)
	}
	if _, err := db.AuthenticateDevice(token, "", ""); err == nil {
		t.Fatal("a device of the old key still works")
	}
	if _, err := db.Session(mine); err != nil {
		t.Fatal("the session that changed the keys was signed out")
	}
	if _, err := db.Session(elsewhere); err == nil {
		t.Fatal("another session survived")
	}
	if _, err := db.AuthenticateDevice(otherToken, "", ""); err != nil {
		t.Fatal("another account's device was removed")
	}
	if _, err := db.Session(theirs); err != nil {
		t.Fatal("another account's session ended")
	}
	if err := db.ReplaceKeys("nobody", "{}", nil, nil, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
}

func TestSessions(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db)
	if _, err := db.Session(""); err == nil {
		t.Fatal("no cookie, but signed in")
	}
	token, err := db.CreateSession(a.ID, Browser{})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := db.Session(token); err != nil || id != a.ID {
		t.Fatalf("a new session: %q %v", id, err)
	}

	// Kept alive by use, but not forever.
	start := clk.now()
	for clk.now().Before(start.Add(SessionMax - 6*time.Hour)) {
		clk.advance(6 * time.Hour)
		if _, err := db.Session(token); err != nil {
			t.Fatalf("the session ended early, at %v", clk.now())
		}
	}
	clk.advance(start.Add(SessionMax).Sub(clk.now())) // less than SessionIdle since its last use
	if _, err := db.Session(token); err == nil {
		t.Fatal("the session outlived SessionMax")
	}

	token, _ = db.CreateSession(a.ID, Browser{})
	clk.advance(SessionIdle)
	if _, err := db.Session(token); err == nil {
		t.Fatal("an idle session didn't end")
	}

	token, _ = db.CreateSession(a.ID, Browser{})
	db.EndSession(token)
	if _, err := db.Session(token); err == nil {
		t.Fatal("a signed-out session still works")
	}
}

func TestSessionsAreBounded(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db)
	first, _ := db.CreateSession(a.ID, Browser{})
	for range 2 * MaxSessions {
		clk.advance(time.Second)
		db.CreateSession(a.ID, Browser{})
	}
	var n int
	db.sql.QueryRow(`SELECT count(*) FROM sessions`).Scan(&n)
	if n != MaxSessions {
		t.Fatalf("%d sessions kept", n)
	}
	if _, err := db.Session(first); err == nil {
		t.Fatal("the least recently used session wasn't the one ended")
	}

	clk.advance(SessionIdle)
	if err := db.PruneSessions(); err != nil {
		t.Fatal(err)
	}
	db.sql.QueryRow(`SELECT count(*) FROM sessions`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d ended sessions kept", n)
	}
}

func TestServerKey(t *testing.T) {
	db, clk, path := open(t)
	k1, err := db.ServerKey()
	if err != nil || len(k1) != 32 {
		t.Fatalf("ServerKey: %x %v", k1, err)
	}
	if k2, _ := db.ServerKey(); !bytes.Equal(k1, k2) {
		t.Fatal("the server key changed")
	}
	db.Close()
	again, _ := Open(path, clk.now)
	defer again.Close()
	if k3, _ := again.ServerKey(); !bytes.Equal(k1, k3) {
		t.Fatal("the server key wasn't kept")
	}
}

// A phone whose app was deleted and installed again takes its old place, and
// keeps the name it has; a setup code replaces its old place.
func TestTheSamePhoneAgain(t *testing.T) {
	db, _, _ := open(t)
	a, other := account(t, db), account(t, db)
	phone, tablet := []byte("phone"), []byte("tablet")
	first, old, err := db.AddSignedInDevice(a.ID, "Pixel 9", phone, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RenameDevice(a.ID, first.ID, "My phone"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.AddSignedInDevice(a.ID, "Tablet", tablet, 2); err != nil {
		t.Fatal(err)
	}
	again, token, err := db.AddSignedInDevice(a.ID, "Pixel 9", phone, 2) // the plan is full: its place is its own
	if err != nil || again.ID != first.ID || again.Name != "My phone" {
		t.Fatalf("signing in again: %+v %v", again, err)
	}
	if _, err := db.AuthenticateDevice(old, "", ""); err == nil {
		t.Error("the old token still works")
	}
	if got, err := db.AuthenticateDevice(token, "", ""); err != nil || got.ID != first.ID {
		t.Error("the new token doesn't work")
	}
	if _, _, err := db.AddSignedInDevice(a.ID, "Another", []byte("another"), 2); !errors.Is(err, ErrTooManyDevices) {
		t.Errorf("another phone, on a full plan: %v", err)
	}
	if b, _, err := db.AddSignedInDevice(other.ID, "Pixel 9", phone, 2); err != nil || b.ID == first.ID {
		t.Errorf("on another account it's another device: %+v %v", b, err)
	}

	// Set up with a code instead.
	d, setup, err := db.AddDevice(a.ID, "Pixel", nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := db.ClaimDevice(setup, claimA, nil, func(id string) []byte {
		if id != a.ID {
			t.Errorf("asked for account %q", id)
		}
		return phone
	}); err != nil {
		t.Fatal(err)
	}
	list, _ := db.Devices(a.ID)
	ids := map[string]bool{}
	for _, d := range list {
		ids[d.ID] = true
	}
	if len(list) != 2 || ids[first.ID] || !ids[d.ID] {
		t.Errorf("after the code: %+v", list)
	}
}

// A browser's list entry says the address it signed in at.
func TestSessionHost(t *testing.T) {
	db, _, _ := open(t)
	a := account(t, db)
	token, err := db.CreateSession(a.ID, Browser{Name: "Chrome on Windows", Host: "clips.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	list, err := db.Sessions(a.ID, token)
	if err != nil || len(list) != 1 || list[0].Host != "clips.example.com" || list[0].Browser != "Chrome on Windows" {
		t.Fatalf("%+v %v", list, err)
	}
}

// A database with update steps from an earlier build isn't used.
func TestEarlierBuildsDatabaseIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec(`PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	other.Close()
	if db, err := Open(path, time.Now); err == nil || !strings.Contains(err.Error(), "older version") {
		if db != nil {
			db.Close()
		}
		t.Fatalf("opened it: %v", err)
	}
}

// claimA is the value one app claims setup codes with.
var claimA = []byte("the app's own value, 32 bytes...")

// A phone that claimed a setup code, and then (its app stopped before its
// first request) signs in with the password, takes that place: and the key
// the code wrapped goes, not stays for good (docs/protocol.md: ten minutes at
// most).
func TestSignedInAfterAClaimForgetsTheSetupKey(t *testing.T) {
	db, _, _ := open(t)
	a := account(t, db)
	phone := []byte("phone")
	d, setup, err := db.AddDevice(a.ID, "Pixel", []byte("wrapped with the code"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := db.ClaimDevice(setup, claimA, nil, func(string) []byte { return phone }); err != nil {
		t.Fatal(err)
	}
	again, _, err := db.AddSignedInDevice(a.ID, "Pixel 9", phone, 100)
	if err != nil || again.ID != d.ID {
		t.Fatalf("signing in: %+v %v", again, err)
	}
	var key, claim []byte
	if err := db.sql.QueryRow(`SELECT setup_key, claim_hash FROM devices WHERE id = ?`, d.ID).Scan(&key, &claim); err != nil {
		t.Fatal(err)
	}
	if key != nil || claim != nil {
		t.Errorf("left: setup_key %q, claim_hash %x", key, claim)
	}
}
