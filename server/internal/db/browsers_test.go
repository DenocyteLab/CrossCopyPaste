package db

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func TestBrowsers(t *testing.T) {
	db, clk, _ := open(t)
	ann, bob := promoAccount(t, db, "ann@example.com"), promoAccount(t, db, "bob@example.com")
	key := func(a Account, cred string) Passkey {
		t.Helper()
		p, err := db.AddPasskey(Passkey{AccountID: a.ID, CredentialID: []byte(cred), PublicKey: []byte{1}, AAGUID: make([]byte, 16), Name: cred})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	one, two, his := key(ann, "one"), key(ann, "two"), key(bob, "his")
	id, other := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	have := func(p Passkey, id []byte, want string) {
		t.Helper()
		got, err := db.UseBrowser(p.ID, id)
		if want == "" && !errors.Is(err, ErrNotFound) || want != "" && (err != nil || string(got) != want) {
			t.Fatalf("%s: %q %v, want %q", p.Name, got, err, want)
		}
	}
	have(one, id, "")

	// For a passkey of one's own, and for that passkey only.
	for _, cred := range []string{"his", "none"} {
		if err := db.AddBrowser(ann.ID, []byte(cred), id, []byte("w")); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: %v", cred, err)
		}
	}
	if err := db.AddBrowser(ann.ID, []byte("one"), id, []byte("first")); err != nil {
		t.Fatal(err)
	}
	have(one, id, "first")
	have(one, other, "")
	have(two, id, "")
	have(his, id, "")
	db.AddBrowser(ann.ID, []byte("one"), id, []byte("again")) // replaces it
	have(one, id, "again")

	// Unused for 90 days, it's forgotten; using it starts that again.
	clk.advance(BrowserTTL - time.Minute)
	have(one, id, "again")
	clk.advance(BrowserTTL - time.Minute)
	have(one, id, "again")
	clk.advance(BrowserTTL)
	have(one, id, "")
	if err := db.PruneBrowsers(); err != nil {
		t.Fatal(err)
	}
	var n int
	if db.sql.QueryRow(`SELECT count(*) FROM browsers`).Scan(&n); n != 0 {
		t.Fatalf("%d left after pruning", n)
	}

	// Changing the password forgets the account's, and nobody else's.
	db.AddBrowser(ann.ID, []byte("one"), id, []byte("w"))
	db.AddBrowser(ann.ID, []byte("two"), id, []byte("w"))
	db.AddBrowser(bob.ID, []byte("his"), id, []byte("w"))
	if err := db.ChangeKeys(ann.ID, "{}", []byte{2}, []byte{2}, ""); err != nil {
		t.Fatal(err)
	}
	have(one, id, "")
	have(two, id, "")
	have(his, id, "w")

	// So do removing the passkey, and resetting the password.
	db.AddBrowser(ann.ID, []byte("one"), id, []byte("w"))
	db.AddBrowser(ann.ID, []byte("two"), id, []byte("w"))
	if err := db.RemovePasskey(ann.ID, one.ID); err != nil {
		t.Fatal(err)
	}
	have(one, id, "")
	have(two, id, "w")
	if err := db.ResetKeys(ann.ID, "{}", []byte{3}, []byte{3}); err != nil {
		t.Fatal(err)
	}
	have(two, id, "")

	// The ones unused longest make room.
	for i := range MaxBrowsers + 5 {
		clk.advance(time.Second)
		if err := db.AddBrowser(bob.ID, []byte("his"), bytes.Repeat([]byte{byte(100 + i)}, 16), []byte("w")); err != nil {
			t.Fatal(err)
		}
	}
	if db.sql.QueryRow(`SELECT count(*) FROM browsers`).Scan(&n); n != MaxBrowsers {
		t.Fatalf("%d browsers", n)
	}
	have(his, bytes.Repeat([]byte{100}, 16), "")
	have(his, bytes.Repeat([]byte{byte(100 + MaxBrowsers + 4)}, 16), "w")
}
