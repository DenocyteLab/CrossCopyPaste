package relay

// Guessing passwords: each wrong one makes the next try wait, longer and
// longer. It counts per account and client together, so nobody can keep
// someone else out of their own account by guessing at it from elsewhere.

import "time"

const (
	loginRetryDelay = time.Second // after any wrong password
	freeTries       = 5           // before the waits grow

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

// waits is how long a client waits after its wrong tries beyond freeTries.
var waits = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

type failures struct {
	n     int
	since time.Time // when counting began
	last  time.Time
}

// guard counts wrong passwords. Auth holds its lock while using it.
type guard struct {
	tries    *recent[failures]  // account and client
	accounts *recent[failures]  // account
	clients  *recent[failures]  // client
	known    *recent[time.Time] // account and client: when it last signed in
}

func newGuard() *guard {
	return &guard{tries: newRecent[failures](maxGuardKeys), accounts: newRecent[failures](maxGuardKeys), clients: newRecent[failures](maxGuardKeys), known: newRecent[time.Time](maxGuardKeys)}
}

// wait is how long client has to wait before it may try account again; 0 is
// not at all. account is an account's ID, or what stands for an address with
// none (which is treated just the same, so nobody can tell them apart).
func (g *guard) wait(account, client string, now time.Time) time.Duration {
	until := now
	later := func(t time.Time) {
		if t.After(until) {
			until = t
		}
	}
	if c, ok := g.clients.get(client); ok && c.n >= clientFailures {
		later(c.since.Add(clientWindow))
	}
	key := account + "|" + client
	t, tried := g.tries.get(key)
	if tried && now.Sub(t.last) < failuresFor {
		delay := loginRetryDelay
		if n := t.n - freeTries; n >= 0 {
			delay = waits[min(n, len(waits)-1)]
		}
		later(t.last.Add(delay))
	}
	if a, ok := g.accounts.get(account); ok && now.Sub(a.since) < accountWindow && a.n >= accountFailures && !g.isKnown(key, now) {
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
	last, ok := g.known.get(key)
	return ok && now.Sub(last) < knownClientFor
}

func (g *guard) failed(account, client string, now time.Time) {
	count := func(m *recent[failures], key string, window time.Duration) {
		f, ok := m.get(key)
		if !ok || now.Sub(f.since) >= window {
			f = failures{since: now}
		}
		f.n++
		f.last = now
		m.set(key, f)
	}
	count(g.tries, account+"|"+client, failuresFor)
	count(g.accounts, account, accountWindow)
	count(g.clients, client, clientWindow)
}

func (g *guard) succeeded(account, client string, now time.Time) {
	key := account + "|" + client
	g.tries.delete(key)
	g.known.set(key, now)
}
