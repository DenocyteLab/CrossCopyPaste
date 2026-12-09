package auth

// Guessing passwords: each wrong one makes the next try wait, longer and
// longer. It counts per account and client together, so nobody can keep
// someone else out of their own account by guessing at it from elsewhere.

import (
	"time"

	"crosscopypaste/server/internal/httpapi"
)

const (
	LoginRetryDelay = time.Second // after any wrong password
	FreeTries       = 5           // before the waits grow

	// All accounts together, from one client.
	clientFailures = 30
	clientWindow   = 10 * time.Minute

	// One account, from all clients together, in a day. Past the first, a
	// client that hasn't signed in to it before gets one try an hour. Past the
	// second, it can't try until the day is over. Those that have signed in
	// carry on, and so do passkeys and "Forgot password?".
	accountFailures    = 100
	accountFailuresMax = 1000
	accountWindow      = 24 * time.Hour

	// A client that signed in to the account this recently is its owner's.
	knownClientFor = 30 * 24 * time.Hour

	// How long wrong tries are remembered.
	failuresFor = 24 * time.Hour

	maxGuardKeys = 100_000
)

// waits is how long a client waits after its wrong tries beyond FreeTries.
var waits = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

type failures struct {
	n     int
	since time.Time // when counting began
	last  time.Time
}

// guard counts wrong passwords. Auth holds its lock while using it.
type guard struct {
	tries    *httpapi.Recent[failures]  // account and client
	accounts *httpapi.Recent[failures]  // account
	clients  *httpapi.Recent[failures]  // client
	known    *httpapi.Recent[time.Time] // account and client: when it last signed in
}

func newGuard() *guard {
	return &guard{tries: httpapi.NewRecent[failures](maxGuardKeys), accounts: httpapi.NewRecent[failures](maxGuardKeys), clients: httpapi.NewRecent[failures](maxGuardKeys), known: httpapi.NewRecent[time.Time](maxGuardKeys)}
}

// wait is how long client has to wait before it may try account again; 0 is
// not at all. account is an account's ID, or what stands for an address with
// none (which is treated just the same, so nobody can tell them apart).
// unguessable: only LoginRetryDelay after a wrong try, nothing more.
func (g *guard) wait(account, client string, now time.Time, unguessable bool) time.Duration {
	until := now
	later := func(t time.Time) {
		if t.After(until) {
			until = t
		}
	}
	if unguessable {
		if t, ok := g.tries.Get(account + "|" + client); ok {
			later(t.last.Add(LoginRetryDelay))
		}
		return until.Sub(now)
	}
	if c, ok := g.clients.Get(client); ok && c.n >= clientFailures {
		later(c.since.Add(clientWindow))
	}
	key := account + "|" + client
	t, tried := g.tries.Get(key)
	if tried && now.Sub(t.last) < failuresFor {
		delay := LoginRetryDelay
		if n := t.n - FreeTries; n >= 0 {
			delay = waits[min(n, len(waits)-1)]
		}
		later(t.last.Add(delay))
	}
	if a, ok := g.accounts.Get(account); ok && now.Sub(a.since) < accountWindow && a.n >= accountFailures && !g.isKnown(key, now) {
		switch {
		case a.n >= accountFailuresMax:
			later(a.since.Add(accountWindow))
		case tried:
			later(t.last.Add(time.Hour))
		}
	}
	return until.Sub(now)
}

func (g *guard) isKnown(key string, now time.Time) bool {
	last, ok := g.known.Get(key)
	return ok && now.Sub(last) < knownClientFor
}

// failed counts a wrong try. real: the account exists (only a real one's
// count is kept at its cap, so made-up addresses can't fill the room for
// kept ones).
func (g *guard) failed(account, client string, now time.Time, real bool) {
	// keepAt: from this many on, the count is kept (httpapi.Recent.Keep), so
	// a flood of other keys can't make the guard forget an account or a
	// client that's at its limit. 0: never kept.
	count := func(m *httpapi.Recent[failures], key string, window time.Duration, keepAt int) {
		f, ok := m.Get(key)
		if !ok || now.Sub(f.since) >= window {
			if ok {
				m.Delete(key)
			}
			f = failures{since: now}
		}
		f.n++
		f.last = now
		if keepAt == 0 || f.n < keepAt {
			m.Set(key, f)
		} else if !m.Keep(key, f) {
			m.Sweep(func(x failures) bool { return now.Sub(x.since) >= window })
			m.Keep(key, f)
		}
	}
	count(g.tries, account+"|"+client, failuresFor, 0)
	keepAccount := 0
	if real {
		keepAccount = accountFailures
	}
	count(g.accounts, account, accountWindow, keepAccount)
	count(g.clients, client, clientWindow, clientFailures)
}

func (g *guard) succeeded(account, client string, now time.Time) {
	key := account + "|" + client
	g.tries.Delete(key)
	g.known.Set(key, now)
}
