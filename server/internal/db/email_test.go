package db

import (
	"errors"
	"testing"
	"time"
)

func TestEmailChange(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db, "ana@example.com")
	if _, err := db.PendingEmailChange(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nothing waiting: %v", err)
	}

	// A second request replaces the first: only its link works.
	old, _, err := db.StartEmailChange(a.ID, "ana.old@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, c, err := db.StartEmailChange(a.ID, "ana.new@example.com")
	if err != nil || c.NewEmail != "ana.new@example.com" || !c.Expires.Equal(clk.now().Add(EmailChangeTTL)) {
		t.Fatalf("%+v %v", c, err)
	}
	if p, err := db.PendingEmailChange(a.ID); err != nil || p != c {
		t.Fatalf("%+v %v", p, err)
	}
	if _, _, err := db.FinishEmailChange(old); !errors.Is(err, ErrUnknownLink) {
		t.Fatalf("the replaced link: %v", err)
	}

	was, now, err := db.FinishEmailChange(token)
	if err != nil || was.Email != "ana@example.com" || now != "ana.new@example.com" {
		t.Fatalf("%+v %q %v", was, now, err)
	}
	got, _ := db.Account(a.ID)
	if got.Email != "ana.new@example.com" || !got.EmailChanged.Equal(clk.now()) {
		t.Fatalf("%+v", got)
	}
	if _, err := db.AccountByEmail("ana@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the old address still finds it: %v", err)
	}
	// Once.
	if _, _, err := db.FinishEmailChange(token); !errors.Is(err, ErrUnknownLink) {
		t.Fatalf("again: %v", err)
	}
	if _, err := db.PendingEmailChange(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("still waiting: %v", err)
	}
}

func TestEmailChangeLinkExpires(t *testing.T) {
	db, clk, _ := open(t)
	a := account(t, db, "ana@example.com")
	token, _, err := db.StartEmailChange(a.ID, "ana.new@example.com")
	if err != nil {
		t.Fatal(err)
	}
	clk.advance(EmailChangeTTL)
	if _, err := db.PendingEmailChange(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an old change is still waiting: %v", err)
	}
	if _, _, err := db.FinishEmailChange(token); !errors.Is(err, ErrUnknownLink) {
		t.Fatalf("an old link: %v", err)
	}
	// Cancelled.
	token, _, _ = db.StartEmailChange(a.ID, "ana.new@example.com")
	if err := db.CancelEmailChange(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.FinishEmailChange(token); !errors.Is(err, ErrUnknownLink) {
		t.Fatalf("a cancelled link: %v", err)
	}
	// Pruned.
	db.StartEmailChange(a.ID, "ana.new@example.com")
	clk.advance(EmailChangeTTL + time.Minute)
	if err := db.PruneCodes(); err != nil {
		t.Fatal(err)
	}
	var n int
	db.sql.QueryRow(`SELECT count(*) FROM email_changes`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d left", n)
	}
}

// The new address can't be one with an account, or a barred one; and a
// suspended account can't change it.
func TestEmailChangeRefused(t *testing.T) {
	db, _, _ := open(t)
	a := account(t, db, "ana@example.com")
	account(t, db, "ben@example.com")

	token, _, _ := db.StartEmailChange(a.ID, "ben@example.com")
	if _, _, err := db.FinishEmailChange(token); !errors.Is(err, ErrExists) {
		t.Fatalf("taken: %v", err)
	}
	db.Bar("cy@example.com")
	token, _, _ = db.StartEmailChange(a.ID, "cy@example.com")
	if _, _, err := db.FinishEmailChange(token); !errors.Is(err, ErrExists) {
		t.Fatalf("barred: %v", err)
	}
	token, _, _ = db.StartEmailChange(a.ID, "ana.new@example.com")
	db.SuspendAccount(a.ID)
	if _, _, err := db.FinishEmailChange(token); !errors.Is(err, ErrSuspended) {
		t.Fatalf("suspended: %v", err)
	}
	if got, _ := db.Account(a.ID); got.Email != "ana@example.com" {
		t.Fatalf("changed anyway: %+v", got)
	}
	// Each refusal ends the change.
	if _, err := db.PendingEmailChange(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("still waiting: %v", err)
	}
	// A deleted account's change goes with it.
	db.UnsuspendAccount(a.ID)
	token, _, _ = db.StartEmailChange(a.ID, "ana.new@example.com")
	db.DeleteAccount(a.ID)
	if _, _, err := db.FinishEmailChange(token); !errors.Is(err, ErrUnknownLink) {
		t.Fatalf("a deleted account's link: %v", err)
	}
	if _, _, err := db.StartEmailChange(a.ID, "x@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a deleted account: %v", err)
	}
}
