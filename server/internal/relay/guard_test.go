package relay

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/db"
	mailer "crosscopypaste/server/internal/mail"
)

// Wrong passwords make the next try wait, longer each time, for that account
// and client only.
func TestGuardWaitsLonger(t *testing.T) {
	g, now := newGuard(), time.Unix(1_800_000_000, 0)
	for i, want := range []time.Duration{time.Second, time.Second, time.Second, time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, time.Hour} {
		if w := g.wait("ana", "c1", now); w != 0 {
			t.Fatalf("try %d had to wait %v", i+1, w)
		}
		g.failed("ana", "c1", now)
		if w := g.wait("ana", "c1", now); w != want {
			t.Fatalf("after %d wrong: wait %v, want %v", i+1, w, want)
		}
		// Not the owner, elsewhere, and not another account.
		if g.wait("ana", "c2", now) != 0 || g.wait("bob", "c1", now) != 0 {
			t.Fatalf("after %d wrong: others wait too", i+1)
		}
		now = now.Add(want)
	}
	g.succeeded("ana", "c1", now)
	g.failed("ana", "c1", now)
	if w := g.wait("ana", "c1", now); w != time.Second {
		t.Fatalf("after signing in, a wrong one waits %v", w)
	}
}

func TestGuardOneClientManyAccounts(t *testing.T) {
	g, now := newGuard(), time.Unix(1_800_000_000, 0)
	for i := range clientFailures {
		g.failed(fmt.Sprint("account", i), "c1", now)
	}
	if w := g.wait("fresh", "c1", now); w != clientWindow {
		t.Fatalf("wait %v", w)
	}
	if w := g.wait("fresh", "c2", now); w != 0 {
		t.Fatalf("another client waits %v", w)
	}
	if w := g.wait("fresh", "c1", now.Add(clientWindow)); w != 0 {
		t.Fatalf("afterwards: wait %v", w)
	}
}

// An account guessed at from everywhere: its owner's own devices carry on.
func TestGuardManyClientsOneAccount(t *testing.T) {
	g, now := newGuard(), time.Unix(1_800_000_000, 0)
	g.succeeded("ana", "home", now)
	for i := range accountFailures {
		g.failed("ana", fmt.Sprint("bot", i), now)
	}
	if w := g.wait("ana", "new", now); w != 0 {
		t.Fatalf("a new client's first try waits %v", w)
	}
	g.failed("ana", "new", now)
	if w := g.wait("ana", "new", now); w != time.Hour {
		t.Fatalf("and its second %v", w)
	}
	for i := range accountFailuresMax {
		g.failed("ana", fmt.Sprint("more", i), now)
	}
	if w := g.wait("ana", "newer", now); w != accountWindow {
		t.Fatalf("a new client waits %v", w)
	}
	if w := g.wait("ana", "home", now); w != 0 {
		t.Fatalf("the owner waits %v", w)
	}
	if w := g.wait("ana", "newer", now.Add(accountWindow)); w != 0 {
		t.Fatalf("the next day: %v", w)
	}
}

func TestRecentIsBounded(t *testing.T) {
	m := newRecent[int](100)
	for i := range 10_000 {
		m.set(fmt.Sprint(i), i)
		if m.len() > 100 {
			t.Fatalf("%d kept", m.len())
		}
	}
	if v, ok := m.get("9999"); !ok || v != 9999 {
		t.Fatal("the newest is gone")
	}
	if _, ok := m.get("0"); ok {
		t.Fatal("the oldest is there")
	}
	m.delete("9999")
	if _, ok := m.get("9999"); ok {
		t.Fatal("deleted, and still there")
	}
}

func TestClientIP(t *testing.T) {
	for addr, want := range map[string]string{
		"203.0.113.7:1234":         "203.0.113.7",
		"[::ffff:203.0.113.7]:1":   "203.0.113.7",
		"[2001:db8:1:2:3:4:5:6]:1": "2001:db8:1:2::/64",
		"[2001:db8:1:2:ffff::]:1":  "2001:db8:1:2::/64",
		"[fe80::1%eth0]:1":         "fe80::/64",
		"odd":                      "odd",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		if got := clientIP(r); got != want {
			t.Errorf("%s: %q, want %q", addr, got, want)
		}
	}
}

func TestLogPath(t *testing.T) {
	for p, want := range map[string]string{
		"/api/devices":                 "/api/devices",
		"/café":                        "/café",
		"/x\n2026/12/04 Setup code: 1": `"/x\n2026/12/04 Setup code: 1"`,
		"/\x1b[31m":                    `"/\x1b[31m"`,
		"/\u202e":                      `"/\u202e"`,
	} {
		if got := logPath(p); got != want {
			t.Errorf("%q: %s, want %s", p, got, want)
		}
	}
}

// A line of the log can't be made up by asking for it.
func TestLogCantBeForged(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.request(e.plain, "GET", "/api/x%0A2026/12/04%2000:00:00%20Setup%20code:%201111-2222", nil)
	for _, line := range e.logs.all() {
		if strings.Contains(line, "\n") {
			t.Errorf("logged %q", line)
		}
	}
}

// Nobody can tell from the answers whether an address has an account: not to
// wrong passwords, however many, and not to wrong codes.
func TestCloudAnswersTheSameForNoAccount(t *testing.T) {
	answers := func(email string) (out []string) {
		e := newCloudEnv(t)
		e.signUp("ana@example.com")
		e.clk.advance(2 * time.Hour) // signing up has limits of its own
		_, wrong, _ := ed25519.GenerateKey(nil)
		for range freeTries + 3 {
			req := e.signedChallenge(e.plain, email, wrong)
			resp, body := e.request(e.plain, "POST", "/api/login", req)
			out = append(out, fmt.Sprint(resp.StatusCode, resp.Header.Get("Retry-After"), body))
			e.clk.advance(2 * time.Second)
		}
		for _, purpose := range []string{"reset", "signup"} {
			resp, body := e.request(e.plain, "POST", "/api/"+purpose, map[string]string{"email": email})
			out = append(out, fmt.Sprint(resp.StatusCode, body))
			for range db.CodeGuesses + 2 {
				_, wrapped, kdf := testKeys()
				req := map[string]any{"email": email, "code": "000000", "kdf": kdf, "publicKey": b64url(wrong.Public().(ed25519.PublicKey)), "wrappedKey": wrapped}
				resp, body := e.request(e.plain, "POST", "/api/"+purpose+"/finish", req)
				out = append(out, fmt.Sprint(resp.StatusCode, resp.Header.Get("Retry-After"), body))
			}
		}
		return out
	}
	has, hasnt := answers("ana@example.com"), answers("nobody@example.com")
	for i := range has {
		if has[i] != hasnt[i] {
			t.Errorf("answer %d: %q with an account, %q without", i, has[i], hasnt[i])
		}
	}
	if !strings.Contains(strings.Join(has, "\n"), "429") || !strings.Contains(strings.Join(has, "\n"), "try again tomorrow") {
		t.Errorf("nothing was held up: %q", has)
	}
}

// Failing once for one unknown address doesn't hold up another.
func TestCloudUnknownAddressesApart(t *testing.T) {
	e := newCloudEnv(t)
	_, wrong, _ := ed25519.GenerateKey(nil)
	for _, email := range []string{"one@example.com", "two@example.com"} {
		resp, body := e.request(e.plain, "POST", "/api/login", e.signedChallenge(e.plain, email, wrong))
		expect(t, resp, body, http.StatusUnauthorized)
	}
}

// Too many wrong codes: not even the right one works, until the day is over.
func TestCloudCodesCantBeGuessedOverTime(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	finish := func(code string) int {
		t.Helper()
		key, wrapped, kdf := testKeys()
		fresh := &person{email: p.email, key: key, wrapped: wrapped, kdf: kdf}
		req := fresh.keys()
		req["email"], req["code"] = p.email, code
		resp, _ := e.request(e.newBrowser(), "POST", "/api/reset/finish", req)
		return resp.StatusCode
	}
	code := func() string {
		t.Helper()
		e.clk.advance(time.Hour)
		resp, body := e.web("POST", "/api/reset", map[string]string{"email": p.email})
		expect(t, resp, body, http.StatusAccepted)
		m := e.mail.next(t)
		if m.Kind != mailer.Reset {
			t.Fatalf("%+v", m)
		}
		return m.Code
	}
	wrong := func(not string) string {
		if not == "111111" {
			return "222222"
		}
		return "111111"
	}
	tried := 0
	for tried < db.CodeGuesses {
		c := code()
		for range min(db.CodeTries-1, db.CodeGuesses-tried) {
			if s := finish(wrong(c)); s != http.StatusBadRequest {
				t.Fatalf("wrong code %d: %d", tried+1, s)
			}
			tried++
		}
	}
	if s := finish(code()); s != http.StatusTooManyRequests {
		t.Fatalf("the right one, after too many: %d", s)
	}
	e.clk.advance(25 * time.Hour)
	if s := finish(code()); s != http.StatusOK {
		t.Fatalf("a day later: %d", s)
	}
}

// Changing the password signs other browsers out, and not this one.
func TestCloudChangingThePasswordEndsOtherSessions(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	other := e.newBrowser()
	resp, body := e.request(other, "POST", "/api/login", e.signedChallenge(other, p.email, p.key))
	expect(t, resp, body, http.StatusOK)
	key, wrapped, kdf := testKeys()
	fresh := &person{email: p.email, key: key, wrapped: wrapped, kdf: kdf}
	req := fresh.keys()
	for k, v := range e.proof(proofPassword, e.browser, p.email, p.key) {
		req[k] = v
	}
	resp, body = e.web("POST", "/api/account/password", req)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.web("GET", "/api/devices", nil)
	expect(t, resp, body, http.StatusOK)
	resp, body = e.request(other, "GET", "/api/devices", nil)
	expect(t, resp, body, http.StatusUnauthorized)
}

func TestThrottledSaysHowLong(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Second: "wait a moment", time.Minute: "in a minute", 5 * time.Minute: "in 5 minutes",
		time.Hour: "in an hour", 24 * time.Hour: "in 24 hours", 59*time.Minute + 50*time.Second: "in 60 minutes",
	} {
		if err := (throttled{d}); !errors.Is(err, errThrottled) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", d, err)
		}
	}
}
