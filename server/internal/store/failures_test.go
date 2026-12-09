package store

import (
	"errors"
	"testing"
)

// Wrong tries at an account are kept across restarts, for a day; made-up
// accounts aren't kept at all.
func TestLoginFailures(t *testing.T) {
	db, clk, path := open(t)
	a := account(t, db)
	for i := 1; i <= 3; i++ {
		f, err := db.AddLoginFailure(a.ID)
		if err != nil || f.N != i || !f.Since.Equal(clk.now()) {
			t.Fatalf("try %d: %+v %v", i, f, err)
		}
	}
	if _, err := db.AddLoginFailure("made-up"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a made-up account: %v", err)
	}
	db.Close()
	db, err := Open(path, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := db.LoginFailures()
	if err != nil || len(list) != 1 || list[0].Account != a.ID || list[0].N != 3 {
		t.Fatalf("after a restart: %+v %v", list, err)
	}
	clk.advance(FailuresWindow)
	if list, _ := db.LoginFailures(); len(list) != 0 {
		t.Fatalf("a day later: %+v", list)
	}
	if f, _ := db.AddLoginFailure(a.ID); f.N != 1 {
		t.Fatalf("a day later, counting starts again: %+v", f)
	}
	clk.advance(FailuresWindow)
	if err := db.PruneLoginFailures(); err != nil {
		t.Fatal(err)
	}
	var n int
	db.sql.QueryRow(`SELECT COUNT(*) FROM login_failures`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d left after pruning", n)
	}
}
