package db

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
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

func account(t *testing.T, db *DB, email string) Account {
	t.Helper()
	a, err := db.CreateAccount(Account{Email: email, KDF: `{"type":"secret"}`, LoginKey: bytes.Repeat([]byte{1}, 32), WrappedKey: bytes.Repeat([]byte{2}, 60)})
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
	_, token, _, err := db.ClaimDevice(setup, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := db.AuthenticateDevice(token, "", ""); !ok {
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
	var v int
	db.sql.QueryRow(`PRAGMA user_version`).Scan(&v)
	if v != len(migrations) {
		t.Fatalf("schema version %d", v)
	}
	a := account(t, db, "")
	db.Close()

	again, err := Open(path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got, err := again.OnlyAccount(); err != nil || got.ID != a.ID {
		t.Fatalf("after reopening: %+v %v", got, err)
	}

	again.sql.Exec(`PRAGMA user_version = 99`)
	again.Close()
	if _, err := Open(path, time.Now); err == nil {
		t.Fatal("opened a database from a newer server")
	}
}

func TestAccounts(t *testing.T) {
	db, _, _ := open(t)
	if _, err := db.OnlyAccount(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before setup: %v", err)
	}
	a := account(t, db, "")
	if got, err := db.OnlyAccount(); err != nil || got.ID != a.ID || got.Email != "" || got.KDF != `{"type":"secret"}` || len(got.LoginKey) != 32 || len(got.WrappedKey) != 60 {
		t.Fatalf("OnlyAccount: %+v %v", got, err)
	}
	if len(a.ID) != 36 || a.ID[14] != '4' {
		t.Fatalf("not a version 4 UUID: %q", a.ID)
	}

	b := account(t, db, "someone@example.com")
	if _, err := db.CreateAccount(Account{Email: "someone@example.com", KDF: "{}", LoginKey: []byte{1}, WrappedKey: []byte{2}}); !errors.Is(err, ErrExists) {
		t.Fatalf("a second account for the same address: %v", err)
	}
	if got, err := db.Account(b.ID); err != nil || got.Email != "someone@example.com" {
		t.Fatalf("Account: %+v %v", got, err)
	}
	if _, err := db.Account("nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
	if _, err := db.OnlyAccount(); err == nil {
		t.Fatal("OnlyAccount with two accounts")
	}
}

// A setup code that isn't used takes the wrapped key with it, whoever looks.
func TestPruneDevices(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db, "")
	used, setup, err := db.AddDevice(a.ID, "Phone", []byte("wrapped"), 100)
	if err != nil {
		t.Fatal(err)
	}
	_, token, _, err := db.ClaimDevice(setup, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := db.AuthenticateDevice(token, "", ""); !ok {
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
	a := account(t, db, "")

	d, setup, err := db.AddDevice(a.ID, "Work laptop", []byte("wrapped"), 100)
	if err != nil || !d.Pending() || d.AccountID != a.ID || len(setup) != 43 {
		t.Fatalf("AddDevice: %+v %q %v", d, setup, err)
	}
	if _, ok := db.AuthenticateDevice(setup, "", ""); ok {
		t.Fatal("a setup token worked as a device token")
	}
	claimed, token, wrapped, err := db.ClaimDevice(setup, nil)
	if string(wrapped) != "wrapped" {
		t.Fatalf("the setup code's wrapped key: %q", wrapped)
	}
	if err != nil || claimed.ID != d.ID || !claimed.Pending() || len(token) != 43 || token == setup {
		t.Fatalf("ClaimDevice: %+v %q %v", claimed, token, err)
	}
	// Claiming again (the answer got lost) replaces the token.
	_, token2, _, err := db.ClaimDevice(setup, nil)
	if err != nil || token2 == token {
		t.Fatalf("claiming again: %v", err)
	}
	if _, ok := db.AuthenticateDevice(token, "", ""); ok {
		t.Fatal("the replaced token still works")
	}
	token = token2

	if _, ok := db.AuthenticateDevice("not-a-token", "", ""); ok {
		t.Fatal("an unknown token worked")
	}
	clk.advance(time.Minute)
	got, ok := db.AuthenticateDevice(token, "android/0.2.0", "clips.example.com")
	if !ok || got.ID != d.ID || got.Pending() || got.App != "android/0.2.0" || got.Host != "clips.example.com" || !got.LastSeen.Equal(clk.now()) {
		t.Fatalf("AuthenticateDevice: %+v %v", got, ok)
	}
	if _, _, _, err := db.ClaimDevice(setup, nil); !errors.Is(err, ErrUnknownSetup) {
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
	if _, ok := db.AuthenticateDevice(token, "", ""); !ok {
		t.Fatal("the token stopped working after reopening")
	}

	if err := db.RemoveDevice(a.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := db.AuthenticateDevice(token, "", ""); ok {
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
	a := account(t, db, "")
	_, setup, _ := db.AddDevice(a.ID, "Phone", nil, 100)
	clk.advance(SetupTTL)
	if _, _, _, err := db.ClaimDevice(setup, nil); !errors.Is(err, ErrUnknownSetup) {
		t.Fatalf("an expired setup code worked: %v", err)
	}
	if list, _ := db.Devices(a.ID); len(list) != 0 {
		t.Fatalf("an expired device is still listed: %+v", list)
	}

	// Claimed but never used: it lapses too.
	_, setup, _ = db.AddDevice(a.ID, "Phone", nil, 100)
	_, token, _, _ := db.ClaimDevice(setup, nil)
	clk.advance(SetupTTL)
	if _, ok := db.AuthenticateDevice(token, "", ""); ok {
		t.Fatal("a token claimed but unused past the setup time worked")
	}

	_, setup, _ = db.AddDevice(a.ID, "Phone", nil, 100)
	clk.advance(SetupTTL - 2*time.Second)
	_, token, _, _ = db.ClaimDevice(setup, nil)
	clk.advance(time.Second)
	if _, ok := db.AuthenticateDevice(token, "", ""); !ok {
		t.Fatal("a setup code was refused before it expired")
	}
	clk.advance(24 * time.Hour)
	if _, ok := db.AuthenticateDevice(token, "", ""); !ok {
		t.Fatal("a set-up device must keep working")
	}
}

func TestDeviceLimit(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db, "")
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
	b := account(t, db, "b@example.com")
	if _, _, err := db.AddDevice(b.ID, "d", nil, 1); err != nil {
		t.Fatal(err)
	}
}

func TestAccountsDontShareDevices(t *testing.T) {
	db, _, _ := open(t)
	a, b := account(t, db, "a@example.com"), account(t, db, "b@example.com")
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
	a, other := account(t, db, ""), account(t, db, "other@example.com")
	_, token := device(t, db, a.ID, "Phone")
	_, otherToken := device(t, db, other.ID, "Theirs")
	mine, _ := db.CreateSession(a.ID, Browser{})
	elsewhere, _ := db.CreateSession(a.ID, Browser{})
	theirs, _ := db.CreateSession(other.ID, Browser{})

	if err := db.ReplaceKeys(a.ID, bytes.Repeat([]byte{9}, 32), bytes.Repeat([]byte{8}, 60), mine); err != nil {
		t.Fatal(err)
	}
	got, _ := db.Account(a.ID)
	if got.LoginKey[0] != 9 || got.WrappedKey[0] != 8 {
		t.Fatalf("keys not replaced: %+v", got)
	}
	if _, ok := db.AuthenticateDevice(token, "", ""); ok {
		t.Fatal("a device of the old key still works")
	}
	if _, ok := db.Session(mine); !ok {
		t.Fatal("the session that changed the keys was signed out")
	}
	if _, ok := db.Session(elsewhere); ok {
		t.Fatal("another session survived")
	}
	if _, ok := db.AuthenticateDevice(otherToken, "", ""); !ok {
		t.Fatal("another account's device was removed")
	}
	if _, ok := db.Session(theirs); !ok {
		t.Fatal("another account's session ended")
	}
	if err := db.ReplaceKeys("nobody", nil, nil, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
}

func TestSessions(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db, "")
	if _, ok := db.Session(""); ok {
		t.Fatal("no cookie, but signed in")
	}
	token, err := db.CreateSession(a.ID, Browser{})
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := db.Session(token); !ok || id != a.ID {
		t.Fatalf("a new session: %q %v", id, ok)
	}

	// Kept alive by use, but not forever.
	start := clk.now()
	for clk.now().Before(start.Add(SessionMax - 6*time.Hour)) {
		clk.advance(6 * time.Hour)
		if _, ok := db.Session(token); !ok {
			t.Fatalf("the session ended early, at %v", clk.now())
		}
	}
	clk.advance(start.Add(SessionMax).Sub(clk.now())) // less than SessionIdle since its last use
	if _, ok := db.Session(token); ok {
		t.Fatal("the session outlived SessionMax")
	}

	token, _ = db.CreateSession(a.ID, Browser{})
	clk.advance(SessionIdle)
	if _, ok := db.Session(token); ok {
		t.Fatal("an idle session didn't end")
	}

	token, _ = db.CreateSession(a.ID, Browser{})
	db.EndSession(token)
	if _, ok := db.Session(token); ok {
		t.Fatal("a signed-out session still works")
	}
}

func TestSessionsAreBounded(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db, "")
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
	if _, ok := db.Session(first); ok {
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

func TestPlans(t *testing.T) {
	db, clk, path := open(t)
	free, err := db.Plan(PlanFree)
	if err != nil || free != (Plan{Name: PlanFree, ClipBytes: 16 << 10, Devices: 3}) {
		t.Fatalf("the free plan's defaults: %+v %v", free, err)
	}
	if p, _ := db.Plan(PlanPremium); p != (Plan{Name: PlanPremium, ClipBytes: 1 << 20, Devices: 24}) {
		t.Fatalf("the premium plan's defaults: %+v", p)
	}
	if _, err := db.Plan("gold"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown plan: %v", err)
	}

	// They're changed; it applies at once, and is kept.
	if err := db.SetPlan(Plan{Name: PlanFree, ClipBytes: 64 << 10, Devices: 5}); err != nil {
		t.Fatal(err)
	}
	if p, _ := db.Plan(PlanFree); p.ClipBytes != 64<<10 || p.Devices != 5 {
		t.Fatalf("after the change: %+v", p)
	}
	for _, bad := range []Plan{
		{Name: PlanFree, ClipBytes: 0, Devices: 3},
		{Name: PlanFree, ClipBytes: MaxClipBytes + 1, Devices: 3},
		{Name: PlanFree, ClipBytes: 1024, Devices: -1},
	} {
		if err := db.SetPlan(bad); !errors.Is(err, ErrBadValue) {
			t.Fatalf("SetPlan(%+v): %v", bad, err)
		}
	}
	if err := db.SetPlan(Plan{Name: "gold", ClipBytes: 1024}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown plan: %v", err)
	}
	list, err := db.Plans()
	if err != nil || len(list) != 2 || list[0].Name != PlanFree || list[1].Name != PlanPremium {
		t.Fatalf("Plans: %+v %v", list, err)
	}

	// A change made straight in the database shows within a minute.
	db.sql.Exec(`UPDATE plans SET devices = 7 WHERE name = 'free'`)
	clk.advance(planCacheTTL)
	if p, _ := db.Plan(PlanFree); p.Devices != 7 {
		t.Fatalf("not re-read: %+v", p)
	}

	db.Close()
	again, err := Open(path, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if p, _ := again.Plan(PlanFree); p.ClipBytes != 64<<10 || p.Devices != 7 {
		t.Fatalf("after reopening: %+v", p)
	}
}

func TestEmailCodes(t *testing.T) {
	db, clk, _ := open(t)
	right, wrong := []byte("right"), []byte("wrong")
	if err := db.UseCode("a@example.com", CodeSignup, right); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("a code never sent: %v", err)
	}
	db.SetCode("a@example.com", CodeSignup, right, 15*time.Minute)
	if err := db.UseCode("a@example.com", CodeReset, right); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("a sign-up code worked for a reset: %v", err)
	}
	if err := db.UseCode("b@example.com", CodeSignup, right); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("a code worked for another address: %v", err)
	}
	if err := db.UseCode("a@example.com", CodeSignup, right); err != nil {
		t.Fatal(err)
	}
	if err := db.UseCode("a@example.com", CodeSignup, right); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("a code worked twice: %v", err)
	}

	// Wrong guesses use it up.
	db.SetCode("a@example.com", CodeSignup, right, 15*time.Minute)
	for range CodeTries - 1 {
		db.UseCode("a@example.com", CodeSignup, wrong)
	}
	if err := db.UseCode("a@example.com", CodeSignup, right); err != nil {
		t.Fatalf("after %d wrong guesses: %v", CodeTries-1, err)
	}
	db.SetCode("a@example.com", CodeSignup, right, 15*time.Minute)
	for range CodeTries {
		db.UseCode("a@example.com", CodeSignup, wrong)
	}
	if err := db.UseCode("a@example.com", CodeSignup, right); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("after %d wrong guesses the right code still worked: %v", CodeTries, err)
	}

	// Codes expire, and a new one replaces the old one.
	db.SetCode("a@example.com", CodeReset, right, 15*time.Minute)
	clk.advance(15 * time.Minute)
	if err := db.UseCode("a@example.com", CodeReset, right); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("an expired code worked: %v", err)
	}
	db.SetCode("a@example.com", CodeReset, right, 15*time.Minute)
	db.SetCode("a@example.com", CodeReset, []byte("newer"), 15*time.Minute)
	if err := db.UseCode("a@example.com", CodeReset, right); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("a replaced code worked: %v", err)
	}
}

func TestCloudAccounts(t *testing.T) {
	db, _, _ := open(t)
	a := account(t, db, "a@example.com")
	if got, err := db.AccountByEmail("a@example.com"); err != nil || got.ID != a.ID || got.Plan != PlanFree {
		t.Fatalf("AccountByEmail: %+v %v", got, err)
	}
	if _, err := db.AccountByEmail("nobody@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown address: %v", err)
	}

	// A new password keeps devices, and the session that made it.
	_, token := device(t, db, a.ID, "Phone")
	session, _ := db.CreateSession(a.ID, Browser{})
	otherSession, _ := db.CreateSession(a.ID, Browser{})
	if err := db.ChangeKeys(a.ID, `{"type":"argon2id"}`, bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{6}, 60), session); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Account(a.ID); got.KDF != `{"type":"argon2id"}` || got.LoginKey[0] != 7 || got.WrappedKey[0] != 6 {
		t.Fatalf("after ChangeKeys: %+v", got)
	}
	if _, ok := db.AuthenticateDevice(token, "", ""); !ok {
		t.Fatal("changing the password removed a device")
	}
	if _, ok := db.Session(session); !ok {
		t.Fatal("changing the password ended its own session")
	}
	if _, ok := db.Session(otherSession); ok {
		t.Fatal("changing the password left another session")
	}

	// A reset (a new content key) removes them.
	if err := db.ResetKeys(a.ID, `{"type":"argon2id"}`, bytes.Repeat([]byte{5}, 32), bytes.Repeat([]byte{4}, 60)); err != nil {
		t.Fatal(err)
	}
	if _, ok := db.AuthenticateDevice(token, "", ""); ok {
		t.Fatal("a device survived a reset")
	}
	if _, ok := db.Session(session); ok {
		t.Fatal("a session survived a reset")
	}

	// Plans.
	if err := db.SetAccountPlan(a.ID, PlanPremium); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Account(a.ID); got.Plan != PlanPremium {
		t.Fatalf("plan: %q", got.Plan)
	}
	if err := db.SetAccountPlan(a.ID, "gold"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown plan: %v", err)
	}

	// Devices that sign in get their own token straight away, within the limit.
	d, tok, err := db.AddSignedInDevice(a.ID, "Laptop", nil, 2)
	if err != nil || d.Pending() {
		t.Fatalf("AddSignedInDevice: %+v %v", d, err)
	}
	if got, ok := db.AuthenticateDevice(tok, "", ""); !ok || got.ID != d.ID {
		t.Fatal("a signed-in device's token doesn't work")
	}
	db.AddSignedInDevice(a.ID, "Tablet", nil, 2)
	if _, _, err := db.AddSignedInDevice(a.ID, "One too many", nil, 2); !errors.Is(err, ErrTooManyDevices) {
		t.Fatalf("over the limit: %v", err)
	}

	// Deleting takes everything with it.
	if err := db.DeleteAccount(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := db.AuthenticateDevice(tok, "", ""); ok {
		t.Fatal("a device of a deleted account still works")
	}
	if _, err := db.AccountByEmail("a@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatal("a deleted account is still there")
	}
	if err := db.DeleteAccount(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting it again: %v", err)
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

func TestPasskeys(t *testing.T) {
	db, clock, _ := open(t)
	a := account(t, db, "ana@example.com")
	b := account(t, db, "bo@example.com")
	if a.PasswordChanged.IsZero() {
		t.Fatal("a new account has no password date")
	}

	p, err := db.AddPasskey(Passkey{AccountID: a.ID, CredentialID: []byte("cred-1"), PublicKey: []byte{1}, AAGUID: make([]byte, 16),
		Backup: true, Transports: []string{"internal", "hybrid"}, Name: "iCloud Keychain", WrappedKey: bytes.Repeat([]byte{7}, 60)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddPasskey(Passkey{AccountID: b.ID, CredentialID: []byte("cred-1"), PublicKey: []byte{1}, AAGUID: []byte{}, Name: "x"}); !errors.Is(err, ErrExists) {
		t.Fatalf("the same credential twice: %v", err)
	}
	if _, err := db.AddPasskey(Passkey{AccountID: "nobody", CredentialID: []byte("cred-9"), PublicKey: []byte{1}, AAGUID: []byte{}, Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("for no account: %v", err)
	}
	got, err := db.PasskeyByCredential([]byte("cred-1"))
	if err != nil || got.ID != p.ID || got.AccountID != a.ID || got.Name != "iCloud Keychain" || len(got.Transports) != 2 || !got.Backup || len(got.WrappedKey) != 60 || !got.LastUsed.IsZero() {
		t.Fatalf("PasskeyByCredential: %+v %v", got, err)
	}
	clock.advance(time.Hour)
	if err := db.UsedPasskey(p.ID, 9); err != nil {
		t.Fatal(err)
	}
	list, _ := db.Passkeys(a.ID)
	if len(list) != 1 || list[0].SignCount != 9 || list[0].LastUsed.IsZero() {
		t.Fatalf("Passkeys: %+v", list)
	}
	if other, _ := db.Passkeys(b.ID); len(other) != 0 {
		t.Fatal("another account's passkeys")
	}
	if err := db.RemovePasskey(b.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed from another account: %v", err)
	}

	// Changing the password keeps passkeys (the content key is the same); a
	// reset makes a new content key, so they go.
	before := a.PasswordChanged
	if err := db.ChangeKeys(a.ID, `{"type":"argon2id"}`, bytes.Repeat([]byte{5}, 32), bytes.Repeat([]byte{4}, 60), ""); err != nil {
		t.Fatal(err)
	}
	if list, _ := db.Passkeys(a.ID); len(list) != 1 {
		t.Fatal("a password change removed a passkey")
	}
	if got, _ := db.Account(a.ID); !got.PasswordChanged.After(before) {
		t.Fatalf("password date: %v, was %v", got.PasswordChanged, before)
	}
	if err := db.ResetKeys(a.ID, `{"type":"argon2id"}`, bytes.Repeat([]byte{5}, 32), bytes.Repeat([]byte{4}, 60)); err != nil {
		t.Fatal(err)
	}
	if list, _ := db.Passkeys(a.ID); len(list) != 0 {
		t.Fatal("a passkey survived a reset")
	}

	// At most MaxPasskeys; deleting the account takes them.
	for i := range MaxPasskeys {
		if _, err := db.AddPasskey(Passkey{AccountID: a.ID, CredentialID: []byte{byte(i)}, PublicKey: []byte{1}, AAGUID: []byte{}, Name: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.AddPasskey(Passkey{AccountID: a.ID, CredentialID: []byte("one more"), PublicKey: []byte{1}, AAGUID: []byte{}, Name: "x"}); !errors.Is(err, ErrTooManyPasskeys) {
		t.Fatalf("over the limit: %v", err)
	}
	if err := db.DeleteAccount(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PasskeyByCredential([]byte{0}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a passkey outlived its account: %v", err)
	}
}

// A phone whose app was deleted and installed again takes its old place, and
// keeps the name it has; a setup code replaces its old place.
func TestTheSamePhoneAgain(t *testing.T) {
	db, _, _ := open(t)
	a, other := account(t, db, "ana@example.com"), account(t, db, "bob@example.com")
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
	if _, ok := db.AuthenticateDevice(old, "", ""); ok {
		t.Error("the old token still works")
	}
	if got, ok := db.AuthenticateDevice(token, "", ""); !ok || got.ID != first.ID {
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
	if _, _, _, err := db.ClaimDevice(setup, func(id string) []byte {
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

// Codes that ran out go, with the addresses they were for; so do an account's
// when it's deleted.
func TestCodesArePruned(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db, "ana@example.com")
	count := func(table string) (n int) {
		t.Helper()
		if err := db.sql.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, email := range []string{"ana@example.com", "bob@example.com"} {
		if err := db.SetCode(email, CodeReset, []byte{1}, time.Minute); err != nil {
			t.Fatal(err)
		}
		if err := db.UseCode(email, CodeReset, []byte{2}); !errors.Is(err, ErrWrongCode) {
			t.Fatal(err)
		}
	}
	if err := db.PruneCodes(); err != nil || count("email_codes") != 2 || count("code_guesses") != 2 {
		t.Fatalf("too soon: %v", err)
	}
	if err := db.DeleteAccount(a.ID); err != nil || count("email_codes") != 1 || count("code_guesses") != 1 {
		t.Fatalf("with the account: %v", err)
	}
	clk.advance(time.Minute)
	if err := db.PruneCodes(); err != nil || count("email_codes") != 0 || count("code_guesses") != 1 {
		t.Fatalf("once it's run out: %v", err)
	}
	clk.advance(24 * time.Hour)
	if err := db.PruneCodes(); err != nil || count("code_guesses") != 0 {
		t.Fatalf("a day later: %v", err)
	}
}

// A browser's list entry says the address it signed in at.
func TestSessionHost(t *testing.T) {
	db, _, _ := open(t)
	a := account(t, db, "")
	token, err := db.CreateSession(a.ID, Browser{Name: "Chrome on Windows", Host: "clips.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	list, err := db.Sessions(a.ID, token)
	if err != nil || len(list) != 1 || list[0].Host != "clips.example.com" || list[0].Browser != "Chrome on Windows" {
		t.Fatalf("%+v %v", list, err)
	}
}

// A database made by an older server gets the newer steps, and keeps what's in it.
func TestOlderDatabaseIsUpdated(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{migrations[0], `PRAGMA user_version = 1`,
		`INSERT INTO accounts (id, kdf, login_key, wrapped_key, created) VALUES ('a', '{"type":"secret"}', x'01', x'02', 0)`,
		`INSERT INTO sessions (hash, account_id, id, browser, signed_in, kept, created, used) VALUES (x'aa', 'a', 's', 'Chrome on Windows', 1, 0, 1, 1)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()

	clk := &fakeClock{t: time.UnixMilli(2)}
	db, err := Open(path, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	db.sql.QueryRow(`PRAGMA user_version`).Scan(&version)
	list, err := db.Sessions("a", "")
	if version != len(migrations) || err != nil || len(list) != 1 || list[0].Browser != "Chrome on Windows" || list[0].Host != "" {
		t.Fatalf("version %d, sessions %+v %v", version, list, err)
	}
	if a, err := db.Account("a"); err != nil || !a.Suspended.IsZero() {
		t.Fatalf("an older account should come through unsuspended: %+v %v", a, err)
	}
}
