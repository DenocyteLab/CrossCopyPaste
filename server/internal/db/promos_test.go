package db

import (
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func promoAccount(t *testing.T, db *DB, email string) Account {
	t.Helper()
	a, err := db.CreateAccount(Account{Email: email, KDF: "{}", LoginKey: []byte(email), WrappedKey: []byte{1}})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCleanPromo(t *testing.T) {
	const code = "CCOPY-7K4M-Q2XP-9DHT"
	for _, ok := range []string{code, "ccopy-7k4m-q2xp-9dht", " 7K4MQ2XP9DHT\n", "CCOPY 7k4m q2xp 9dht", "7K4M–Q2XP—9DHT"} {
		if got := CleanPromo(ok); got != code {
			t.Errorf("%q: %q", ok, got)
		}
	}
	for _, bad := range []string{"", "CCOPY", "CCOPY-7K4M-Q2XP-9DH", "CCOPY-7K4M-Q2XP-9DHTT", "CCOPY-7K4M-Q2XP-9DH0", "CCOPY-7K4M-Q2XP-9DH!", strings.Repeat("A", 200)} {
		if got := CleanPromo(bad); got != "" {
			t.Errorf("%q: %q", bad, got)
		}
	}
}

func TestPromos(t *testing.T) {
	db, clk, _ := open(t)
	ann, bob := promoAccount(t, db, "ann@example.com"), promoAccount(t, db, "bob@example.com")

	for _, percent := range []int{0, 101, -5} {
		if _, err := db.AddPromo(percent, time.Time{}, ""); !errors.Is(err, ErrBadValue) {
			t.Errorf("%d%%: %v", percent, err)
		}
	}
	if _, err := db.AddPromo(100, clk.now(), ""); !errors.Is(err, ErrBadValue) {
		t.Errorf("already over: %v", err)
	}
	free, err := db.AddPromo(100, clk.now().Add(time.Hour), "a friend")
	if err != nil || !regexp.MustCompile(`^CCOPY(-[2-9A-HJ-KM-NP-Z]{4}){3}$`).MatchString(free.Code) {
		t.Fatalf("%+v %v", free, err)
	}
	if got, err := db.Promo(free.Code); err != nil || got != free {
		t.Fatalf("%+v, want %+v (%v)", got, free, err)
	}

	// Only a code for the whole price gives Premium, and using it records who and when.
	part, _ := db.AddPromo(30, time.Time{}, "")
	if err := db.UsePromo(part.Code, ann.ID); !errors.Is(err, ErrPromoNotFree) {
		t.Fatalf("30%%: %v", err)
	}
	if err := db.UsePromo("CCOPY-2222-2222-2222", ann.ID); !errors.Is(err, ErrBadPromo) {
		t.Fatalf("no such code: %v", err)
	}
	if err := db.UsePromo(free.Code, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no such account: %v", err)
	}
	clk.advance(time.Minute)
	if err := db.UsePromo(free.Code, ann.ID); err != nil {
		t.Fatal(err)
	}
	if a, _ := db.Account(ann.ID); a.Plan != PlanPremium {
		t.Fatalf("plan: %s", a.Plan)
	}
	if err := db.UsePromo(free.Code, bob.ID); !errors.Is(err, ErrBadPromo) {
		t.Fatalf("used twice: %v", err)
	}
	if a, _ := db.Account(bob.ID); a.Plan != PlanFree {
		t.Fatalf("bob's plan: %s", a.Plan)
	}
	find := func(code string) Promo {
		t.Helper()
		all, err := db.Promos()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range all {
			if p.Code == code {
				return p
			}
		}
		t.Fatalf("%s isn't listed", code)
		return Promo{}
	}
	if p := find(free.Code); p.AccountID != ann.ID || p.Email != ann.Email || !p.Used.Equal(clk.now()) || p.Note != "a friend" {
		t.Fatalf("who used it: %+v", p)
	}

	// Someone with Premium doesn't waste a code.
	second, _ := db.AddPromo(100, time.Time{}, "")
	if err := db.UsePromo(second.Code, ann.ID); !errors.Is(err, ErrAlreadyPremium) {
		t.Fatalf("already Premium: %v", err)
	}
	if _, err := db.Promo(second.Code); err != nil {
		t.Fatalf("the code was wasted: %v", err)
	}

	// An expired code doesn't work.
	short, _ := db.AddPromo(100, clk.now().Add(time.Hour), "")
	clk.advance(time.Hour)
	if err := db.UsePromo(short.Code, bob.ID); !errors.Is(err, ErrBadPromo) {
		t.Fatalf("expired: %v", err)
	}

	// Unused codes can be cancelled; a used one stays as a record.
	if err := db.RemovePromo(second.Code); err != nil {
		t.Fatal(err)
	}
	if err := db.RemovePromo(free.Code); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancelled a used code: %v", err)
	}

	// Deleting the account keeps when it was used, but not by whom.
	if err := db.DeleteAccount(ann.ID); err != nil {
		t.Fatal(err)
	}
	if p := find(free.Code); p.AccountID != "" || p.Email != "" || p.Used.IsZero() {
		t.Fatalf("after deleting the account: %+v", p)
	}
	if err := db.UsePromo(free.Code, bob.ID); !errors.Is(err, ErrBadPromo) {
		t.Fatalf("used again after its account went: %v", err)
	}
}

// Two accounts using the same code at once: one gets Premium.
func TestPromoRace(t *testing.T) {
	db, _, _ := open(t)
	p, err := db.AddPromo(100, time.Time{}, "")
	if err != nil {
		t.Fatal(err)
	}
	var accounts []Account
	for _, e := range []string{"a@example.com", "b@example.com", "c@example.com", "d@example.com"} {
		accounts = append(accounts, promoAccount(t, db, e))
	}
	var wg sync.WaitGroup
	for _, a := range accounts {
		wg.Go(func() { db.UsePromo(p.Code, a.ID) })
	}
	wg.Wait()
	n := 0
	for _, a := range accounts {
		if a, _ := db.Account(a.ID); a.Plan == PlanPremium {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d accounts got Premium", n)
	}
}
