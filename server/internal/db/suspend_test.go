package db

import (
	"errors"
	"testing"
	"time"
)

func TestSuspend(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db, "ana@example.com")
	other := account(t, db, "ben@example.com")
	_, setup, err := db.AddDevice(a.ID, "Pixel", nil, 100)
	if err != nil {
		t.Fatal(err)
	}

	if err := db.SuspendAccount(a.ID); err != nil {
		t.Fatal(err)
	}
	when := clk.now()
	clk.advance(time.Minute)
	if err := db.SuspendAccount(a.ID); err != nil { // again: keeps the first time
		t.Fatal(err)
	}
	got, _ := db.Account(a.ID)
	if !got.Suspended.Equal(when) {
		t.Fatalf("suspended %v, want %v", got.Suspended, when)
	}
	if s, err := db.Suspended(a.ID); !s || err != nil {
		t.Fatalf("Suspended = %v, %v", s, err)
	}
	if s, err := db.Suspended(other.ID); s || err != nil {
		t.Fatalf("another account: Suspended = %v, %v", s, err)
	}
	if s, err := db.Suspended("nobody"); s || err != nil {
		t.Fatalf("no account: Suspended = %v, %v", s, err)
	}
	// Its setup codes stop working.
	if _, _, _, err := db.ClaimDevice(setup, nil); !errors.Is(err, ErrSuspended) {
		t.Fatalf("claiming a suspended account's setup code: %v", err)
	}

	if err := db.UnsuspendAccount(a.ID); err != nil {
		t.Fatal(err)
	}
	if s, _ := db.Suspended(a.ID); s {
		t.Fatal("still suspended")
	}
	if _, _, _, err := db.ClaimDevice(setup, nil); err != nil {
		t.Fatalf("after unsuspending, the setup code should work again: %v", err)
	}
	if err := db.SuspendAccount("nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("suspending no account: %v", err)
	}
}

func TestBar(t *testing.T) {
	db, _, _ := open(t)
	if b, err := db.Barred("ana@example.com"); b || err != nil {
		t.Fatalf("Barred = %v, %v", b, err)
	}
	if err := db.Bar("ana@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := db.Bar("ana@example.com"); err != nil { // again: nothing more
		t.Fatal(err)
	}
	if b, _ := db.Barred("ana@example.com"); !b {
		t.Fatal("not barred")
	}
	if b, _ := db.Barred("ben@example.com"); b {
		t.Fatal("another address is barred")
	}
	// Only a scrambled form is kept.
	var n int
	if err := db.sql.QueryRow(`SELECT count(*) FROM barred WHERE instr(hash, 'ana') > 0`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the address is in the table: %d %v", n, err)
	}
	if err := db.Unbar("ana@example.com"); err != nil {
		t.Fatal(err)
	}
	if b, _ := db.Barred("ana@example.com"); b {
		t.Fatal("still barred")
	}
	if err := db.Unbar("ana@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unbarring an address that isn't barred: %v", err)
	}
}

// Deleting a suspended account bars its address; deleting any other doesn't.
func TestDeletingASuspendedAccountBarsIt(t *testing.T) {
	db, _, _ := open(t)
	a := account(t, db, "ana@example.com")
	b := account(t, db, "ben@example.com")
	if err := db.SuspendAccount(a.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a.ID, b.ID} {
		if err := db.DeleteAccount(id); err != nil {
			t.Fatal(err)
		}
	}
	if barred, _ := db.Barred("ana@example.com"); !barred {
		t.Fatal("a deleted suspended account's address should be barred")
	}
	if barred, _ := db.Barred("ben@example.com"); barred {
		t.Fatal("a deleted account's address shouldn't be barred")
	}
	if err := db.DeleteAccount(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting it again: %v", err)
	}
}

func TestSettings(t *testing.T) {
	db, _, _ := open(t)
	if _, err := db.ServerKey(); err != nil { // kept in the same table
		t.Fatal(err)
	}
	if m, err := db.Settings(); err != nil || len(m) != 0 {
		t.Fatalf("%v %v", m, err)
	}
	for _, kv := range [][2]string{{"CCOPY_PREMIUM_PRICE", "$4.99"}, {"CCOPY_PREMIUM_PRICE", "$3.99"}, {"CCOPY_CONTACT", ""}} {
		if err := db.SetSetting(kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	m, err := db.Settings()
	if err != nil || len(m) != 2 || m["CCOPY_PREMIUM_PRICE"] != "$3.99" || m["CCOPY_CONTACT"] != "" {
		t.Fatalf("%v %v", m, err)
	}
	if err := db.UnsetSetting("CCOPY_CONTACT"); err != nil {
		t.Fatal(err)
	}
	if err := db.UnsetSetting("CCOPY_CONTACT"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unsetting it again: %v", err)
	}
	// The server key isn't a setting, and can't be changed or removed as one.
	if err := db.SetSetting("server_key", "x"); err == nil {
		t.Fatal("changed the server key")
	}
	if err := db.UnsetSetting("server_key"); err == nil {
		t.Fatal("removed the server key")
	}
	if m, _ := db.Settings(); len(m) != 1 {
		t.Fatalf("%v", m)
	}
}
