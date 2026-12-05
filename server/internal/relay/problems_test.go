package relay

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	mailer "crosscopypaste/server/internal/mail"
)

func TestProblemLine(t *testing.T) {
	got := problemLine("server-error", "path", "/api/login", "status", 500, "error", `said "no" twice`, "empty", "")
	want := `problem server-error path=/api/login status=500 error="said \"no\" twice" empty=""`
	if got != want {
		t.Fatalf("%s\nwant %s", got, want)
	}
}

// problems are the problem lines logged so far.
func (e *testEnv) problems() []string {
	var out []string
	for _, l := range e.logs.all() {
		if strings.HasPrefix(l, "problem ") {
			out = append(out, l)
		}
	}
	return out
}

// hasProblem checks that a problem line starting with want was logged.
func (e *testEnv) hasProblem(want string) {
	e.t.Helper()
	for _, l := range e.problems() {
		if strings.HasPrefix(l, want) {
			return
		}
	}
	e.t.Fatalf("no line %q in:\n%s", want, strings.Join(e.problems(), "\n"))
}

func TestProblemsAreLogged(t *testing.T) {
	e := newCloudEnv(t)
	e.server.store.expired = func(account, from string, bytes int64) {
		e.server.problem("clip-expired", "account", account, "device", from, "bytes", bytes)
	}
	p := e.signUp("ana@example.com")
	acct, _ := e.db.AccountByEmail("ana@example.com")
	resp, body := e.deviceSignIn(p, "Phone")
	expect(t, resp, body, http.StatusCreated)
	phone := decode[map[string]string](t, body)

	// Too big for the plan.
	resp, body = e.device(phone["token"], "PUT", "/clip", clipBody(strings.Repeat("x", 20000), 20000))
	expect(t, resp, body, http.StatusRequestEntityTooLarge)
	// (So far over that it isn't read to the end: no size, just the limit.)
	e.hasProblem("problem clip-too-big account=" + acct.ID + " device=" + phone["id"] + " limit=16384")

	// The server's memory is full.
	e.server.store.SetLimits(10*time.Minute, 10)
	resp, body = e.device(phone["token"], "PUT", "/clip", clipBody(strings.Repeat("x", 100), 100))
	expect(t, resp, body, http.StatusServiceUnavailable)
	e.hasProblem("problem memory-full account=" + acct.ID + " device=" + phone["id"])
	e.server.store.SetLimits(10*time.Minute, 0)

	// A clip nobody received runs out; one that a device had doesn't count.
	resp, body = e.device(phone["token"], "PUT", "/clip", clipBody(strings.Repeat("x", 100), 100))
	expect(t, resp, body, http.StatusNoContent)
	e.clk.advance(11 * time.Minute)
	e.web("GET", "/api/clip", nil)
	e.hasProblem("problem clip-expired account=" + acct.ID + " device=" + phone["id"])
	resp, body = e.device(phone["token"], "PUT", "/clip", clipBody(strings.Repeat("x", 100), 100))
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(phone["token"], "GET", "/clip", nil)
	expect(t, resp, body, http.StatusOK)
	e.clk.advance(11 * time.Minute)
	e.web("GET", "/api/clip", nil)
	if n := strings.Count(strings.Join(e.problems(), "\n"), "clip-expired"); n != 1 {
		t.Fatalf("%d clip-expired lines", n)
	}

	// The plan's device limit (3 on Free).
	e.web("POST", "/api/login", e.signedChallenge(e.browser, p.email, p.key)) // signed out by now
	for _, name := range []string{"Laptop", "Tablet"} {
		resp, body = e.deviceSignIn(p, name)
		expect(t, resp, body, http.StatusCreated)
	}
	resp, body = e.deviceSignIn(p, "One too many")
	if resp.StatusCode < 400 {
		t.Fatalf("a 4th device: %d %s", resp.StatusCode, body)
	}
	e.hasProblem("problem device-limit account=" + acct.ID + " limit=3")

	// A setup code that's used, or ran out.
	resp, body = e.device("not-a-setup-token", "POST", "/device/claim", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	e.hasProblem("problem setup-code-refused reason=used-or-expired")

	// A server error says what it was.
	e.db.Close()
	e.clk.advance(time.Minute)
	resp, body = e.web("POST", "/api/signup", map[string]string{"email": "ben@example.com"})
	expect(t, resp, body, http.StatusInternalServerError)
	e.hasProblem("problem server-error method=POST path=/api/signup status=500 error=")

	// Never an address.
	for _, l := range e.problems() {
		if strings.Contains(l, "@") {
			t.Errorf("an address in: %s", l)
		}
	}
}

type failingMail struct{}

func (failingMail) Send(context.Context, mailer.Message) error {
	return errors.New("454 Throttling failure for ana@example.com")
}

func TestEmailFailedIsLogged(t *testing.T) {
	e := newCloudEnvSending(t, failingMail{})
	resp, body := e.web("POST", "/api/signup", map[string]string{"email": "ana@example.com"})
	expect(t, resp, body, http.StatusAccepted)
	for i := 0; i < 100 && len(e.problems()) == 0; i++ {
		time.Sleep(10 * time.Millisecond) // sent in the background
	}
	e.hasProblem(`problem email-failed email=confirm error="454 Throttling failure for a`)
	if strings.Contains(strings.Join(e.problems(), "\n"), "ana@example.com") {
		t.Fatalf("the address is in the log: %v", e.problems())
	}
}

// Past the free tries, wrong passwords for a real account slow it down, and
// the log says so; an address without an account isn't logged.
func TestSignInSlowedIsLogged(t *testing.T) {
	clk := newClock()
	logs := &logBuffer{}
	a := NewAuth(clk.now, logs.logf)
	pub, _, _ := ed25519.GenerateKey(nil)
	for i := 0; i < freeTries+1; i++ {
		ch := a.Challenge("acct-1")
		if err := a.VerifySignature(proofLogin, "acct-1", "203.0.113.7", pub, ch, make([]byte, ed25519.SignatureSize)); err == nil {
			t.Fatal("a wrong signature passed")
		}
		ch = a.Challenge("none-x")
		a.VerifySignature(proofLogin, "none-x", "203.0.113.8", nil, ch, make([]byte, ed25519.SignatureSize))
		clk.advance(time.Hour)
	}
	out := logs.String()
	if !strings.Contains(out, "problem sign-in-slowed account=acct-1 wait=") || strings.Contains(out, "none-x") || strings.Contains(out, "203.0.113") {
		t.Fatalf("%s", out)
	}
}

// The stats line comes when something changed.
func TestStatsLine(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.server.logStats()
	e.server.logStats()
	if err := e.store.Put("a", Clip{IV: make([]byte, ivSize), Data: make([]byte, 100)}); err != nil {
		t.Fatal(err)
	}
	e.server.logStats()
	var stats []string
	for _, l := range e.logs.all() {
		if strings.HasPrefix(l, "stats ") {
			stats = append(stats, l)
		}
	}
	if len(stats) != 2 || stats[0] != "stats clips=0 bytes=0 budget=0 sent=0" || !strings.HasPrefix(stats[1], "stats clips=1 bytes=") || !strings.HasSuffix(stats[1], " sent=1") {
		t.Fatalf("%q", stats)
	}
}

// Stopping logs the stats line once more, so the clips sent since the last
// minute's line are counted too.
func TestStatsLineWhenStopping(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.server.logStats()
	if err := e.store.Put("a", Clip{IV: make([]byte, ivSize), Data: make([]byte, 100)}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.server.Run(ctx)
	var last string
	for _, l := range e.logs.all() {
		if strings.HasPrefix(l, "stats ") {
			last = l
		}
	}
	if !strings.HasSuffix(last, " sent=1") {
		t.Fatalf("the last stats line: %q", last)
	}
}
