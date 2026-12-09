package auth

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestGuardWaitsLonger(t *testing.T) {
	g, now := newGuard(), time.Unix(1_800_000_000, 0)
	for i, want := range []time.Duration{time.Second, time.Second, time.Second, time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, time.Hour} {
		if w := g.wait("ana", "c1", now, false); w != 0 {
			t.Fatalf("try %d had to wait %v", i+1, w)
		}
		g.failed("ana", "c1", now, true)
		if w := g.wait("ana", "c1", now, false); w != want {
			t.Fatalf("after %d wrong: wait %v, want %v", i+1, w, want)
		}
		// Not the owner, elsewhere, and not another account.
		if g.wait("ana", "c2", now, false) != 0 || g.wait("bob", "c1", now, false) != 0 {
			t.Fatalf("after %d wrong: others wait too", i+1)
		}
		now = now.Add(want)
	}
	g.succeeded("ana", "c1", now)
	g.failed("ana", "c1", now, true)
	if w := g.wait("ana", "c1", now, false); w != time.Second {
		t.Fatalf("after signing in, a wrong one waits %v", w)
	}
}

func TestGuardOneClientManyAccounts(t *testing.T) {
	g, now := newGuard(), time.Unix(1_800_000_000, 0)
	for i := range clientFailures {
		g.failed(fmt.Sprint("account", i), "c1", now, true)
	}
	if w := g.wait("fresh", "c1", now, false); w != clientWindow {
		t.Fatalf("wait %v", w)
	}
	if w := g.wait("fresh", "c2", now, false); w != 0 {
		t.Fatalf("another client waits %v", w)
	}
	if w := g.wait("fresh", "c1", now.Add(clientWindow), false); w != 0 {
		t.Fatalf("afterwards: wait %v", w)
	}
}

func TestGuardManyClientsOneAccount(t *testing.T) {
	g, now := newGuard(), time.Unix(1_800_000_000, 0)
	g.succeeded("ana", "home", now)
	for i := range accountFailures {
		g.failed("ana", fmt.Sprint("bot", i), now, true)
	}
	if w := g.wait("ana", "new", now, false); w != 0 {
		t.Fatalf("a new client's first try waits %v", w)
	}
	g.failed("ana", "new", now, true)
	if w := g.wait("ana", "new", now, false); w != time.Hour {
		t.Fatalf("and its second %v", w)
	}
	for i := range accountFailuresMax {
		g.failed("ana", fmt.Sprint("more", i), now, true)
	}
	if w := g.wait("ana", "newer", now, false); w != accountWindow {
		t.Fatalf("a new client waits %v", w)
	}
	if w := g.wait("ana", "home", now, false); w != 0 {
		t.Fatalf("the owner waits %v", w)
	}
	if w := g.wait("ana", "newer", now.Add(accountWindow), false); w != 0 {
		t.Fatalf("the next day: %v", w)
	}
}

func TestThrottledSaysHowLong(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Second: "wait a moment", time.Minute: "in a minute", 5 * time.Minute: "in 5 minutes",
		time.Hour: "in an hour", 24 * time.Hour: "in 24 hours", 59*time.Minute + 50*time.Second: "in 60 minutes",
	} {
		if err := (Throttled{d}); !errors.Is(err, ErrThrottled) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", d, err)
		}
	}
}

// With a secret nobody can guess, wrong tries only wait a second: no growing
// waits and no caps, so a stranger behind the same tunnel can't keep the
// owner out.
func TestGuardUnguessable(t *testing.T) {
	g, now := newGuard(), time.Unix(1_800_000_000, 0)
	for i := 0; i < accountFailuresMax+clientFailures; i++ {
		g.failed("owner", "tunnel", now, true)
		now = now.Add(time.Second)
	}
	if w := g.wait("owner", "tunnel", now, true); w != 0 {
		t.Fatalf("waits %v a second after the last wrong try", w)
	}
	g.failed("owner", "tunnel", now, true)
	if w := g.wait("owner", "tunnel", now, true); w != LoginRetryDelay {
		t.Fatalf("waits %v right after a wrong try", w)
	}
	if w := g.wait("owner", "tunnel", now, false); w < time.Hour {
		t.Fatalf("without it, the same tries wait only %v", w)
	}
}

// An account at its daily cap isn't forgotten when a flood of wrong tries at
// made-up accounts, from many addresses, comes.
func TestGuardRemembersAnAccountAtItsCap(t *testing.T) {
	g, now := newGuard(), time.Unix(1_800_000_000, 0)
	for i := 0; i < accountFailuresMax; i++ {
		g.failed("ana", fmt.Sprint("c", i), now, true)
	}
	if w := g.wait("ana", "new-client", now, false); w < time.Hour {
		t.Fatalf("at the cap, a new client waits %v", w)
	}
	for i := 0; i < 2*maxGuardKeys; i++ {
		g.failed(fmt.Sprint("made-up-", i), fmt.Sprint("flood-", i/clientFailures), now, false)
	}
	if w := g.wait("ana", "new-client", now, false); w < time.Hour {
		t.Fatalf("after the flood, a new client waits only %v", w)
	}

	// An address with no account isn't kept at its cap: made-up addresses
	// can't fill the room for real accounts.
	for i := 0; i < accountFailuresMax; i++ {
		g.failed("made-up", fmt.Sprint("d", i), now, false)
	}
	for i := 0; i < 2*maxGuardKeys; i++ {
		g.failed(fmt.Sprint("other-", i), fmt.Sprint("flood-", i/clientFailures), now, false)
	}
	if w := g.wait("made-up", "new-client", now, false); w != 0 {
		t.Fatalf("a made-up address was kept: a new client waits %v", w)
	}
}

// Wrong tries at a real account are reported (to be kept in the database),
// and a count put back after a restart holds.
func TestCountAndRestoreFailures(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := New(func() time.Time { return now }, t.Logf, func(string, ...any) {})
	var counted []string
	a.CountFailure = func(account string) { counted = append(counted, account) }
	pub, _, _ := ed25519.GenerateKey(nil)
	for _, account := range []string{"real", "made-up"} {
		key := pub
		if account == "made-up" {
			key = nil
		}
		c := a.Challenge(account)
		if err := a.VerifySignature(ProofLogin, account, "c1", key, c, make([]byte, ed25519.SignatureSize)); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("%s: %v", account, err)
		}
	}
	if len(counted) != 1 || counted[0] != "real" {
		t.Fatalf("counted %v", counted)
	}

	// After a restart, which clients signed in before is gone: a count past
	// the cap comes back at the cap, where the hourly rule holds, not a stop
	// for everyone (the owner included) until the day is over.
	b := New(func() time.Time { return now }, t.Logf, func(string, ...any) {})
	b.RestoreFailures("real", accountFailuresMax, now.Add(-time.Hour))
	if w := b.guard.wait("real", "owner", now, false); w != 0 {
		t.Fatalf("after a restart, a client's first try waits %v", w)
	}
	b.guard.failed("real", "stranger", now, true)
	if w := b.guard.wait("real", "stranger", now, false); w != time.Hour {
		t.Fatalf("after a restart and a wrong try, a client waits %v", w)
	}
	for i := 0; i < 2*maxGuardKeys; i++ {
		b.guard.failed(fmt.Sprint("made-up-", i), fmt.Sprint("flood-", i/clientFailures), now, false)
	}
	b.guard.failed("real", "stranger2", now, true)
	if w := b.guard.wait("real", "stranger2", now, false); w != time.Hour {
		t.Fatalf("the restored count was forgotten: a client waits %v", w)
	}
	// Past the cap again, the stop is back.
	for i := 0; i < accountFailuresMax; i++ {
		b.guard.failed("real", fmt.Sprint("more", i), now, true)
	}
	if w := b.guard.wait("real", "owner", now, false); w < time.Hour {
		t.Fatalf("back at the cap, a new client waits %v", w)
	}
	// Under the cap, nothing changes.
	b.RestoreFailures("few", 10, now.Add(-time.Hour))
	if f, _ := b.guard.accounts.Get("few"); f.n != 10 {
		t.Fatalf("restored %d of 10", f.n)
	}
}
