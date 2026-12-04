package relay

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// logBuffer keeps what the server logs, for tests. Safe from any goroutine:
// emails are sent, and clips expire, in the background.
type logBuffer struct {
	mu    sync.Mutex
	lines []string
}

func (l *logBuffer) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

// all is a copy of the lines so far.
func (l *logBuffer) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

func (l *logBuffer) String() string { return strings.Join(l.all(), "\n") }

var setupCodeLine = regexp.MustCompile(`Setup code: (\d{4})-(\d{4})`)

// lastSetupCode is the newest setup code in the log, as typed by a person.
func (l *logBuffer) lastSetupCode(t *testing.T) string {
	t.Helper()
	lines := l.all()
	for i := len(lines) - 1; i >= 0; i-- {
		if m := setupCodeLine.FindStringSubmatch(lines[i]); m != nil {
			return m[1] + "-" + m[2]
		}
	}
	t.Fatalf("no setup code in the log:\n%s", l)
	return ""
}

func newTestAuth() (*Auth, *fakeClock, *logBuffer) {
	clk := newClock()
	logs := &logBuffer{}
	return NewAuth(clk.now, logs.logf), clk, logs
}

func TestSetupCode(t *testing.T) {
	a, clk, logs := newTestAuth()
	a.NewSetupCode("hint")
	code := logs.lastSetupCode(t)
	if !strings.Contains(logs.String(), "(hint)") {
		t.Fatalf("hint missing: %s", logs)
	}
	if err := a.CheckSetupCode("0000-0000x"); !errors.Is(err, errWrongSetupCode) {
		t.Fatalf("wrong code: %v", err)
	}
	if err := a.CheckSetupCode(code); !errors.Is(err, errThrottled) {
		t.Fatalf("straight after a failure: %v", err)
	}
	clk.advance(setupRetryDelay)
	if err := a.CheckSetupCode(" " + strings.ReplaceAll(code, "-", " ") + " "); err != nil {
		t.Fatalf("right code with spaces: %v", err)
	}
	a.SetupDone()
	if err := a.CheckSetupCode(code); !errors.Is(err, ErrAlreadySetUp) {
		t.Fatalf("after setup: %v", err)
	}
}

func TestSetupCodeReplacedAfterTooManyFailures(t *testing.T) {
	a, clk, logs := newTestAuth()
	a.NewSetupCode("hint")
	first := logs.lastSetupCode(t)
	wrong := "1111-1111"
	if first == wrong {
		wrong = "2222-2222"
	}
	for range maxSetupFailures {
		clk.advance(setupRetryDelay)
		if err := a.CheckSetupCode(wrong); !errors.Is(err, errWrongSetupCode) {
			t.Fatal(err)
		}
	}
	second := logs.lastSetupCode(t)
	clk.advance(setupRetryDelay)
	if second != first {
		if err := a.CheckSetupCode(first); !errors.Is(err, errWrongSetupCode) {
			t.Fatalf("the old code still works: %v", err)
		}
		clk.advance(setupRetryDelay)
	}
	if err := a.CheckSetupCode(second); err != nil {
		t.Fatalf("new code: %v", err)
	}
}

func TestLoginSignature(t *testing.T) {
	a, clk, _ := newTestAuth()
	pub, priv, _ := ed25519.GenerateKey(nil)
	sign := func(c string) []byte { return ed25519.Sign(priv, proofMessage(proofLogin, c)) }

	c := a.Challenge("acct")
	if who, ok := a.ChallengeAccount(c); !ok || who != "acct" {
		t.Fatalf("ChallengeAccount: %q %v", who, ok)
	}
	if err := a.VerifySignature(proofLogin, "acct", "1.2.3.4", pub, c, sign(c)); err != nil {
		t.Fatalf("good signature: %v", err)
	}
	if err := a.VerifySignature(proofLogin, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, errBadChallenge) {
		t.Fatalf("challenge reused: %v", err)
	}
	if _, ok := a.ChallengeAccount(c); ok {
		t.Fatal("a used challenge is still waiting")
	}

	// A challenge only works for the account it was handed out for.
	c = a.Challenge("other")
	if err := a.VerifySignature(proofLogin, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, errBadChallenge) {
		t.Fatalf("another account's challenge: %v", err)
	}

	// A signature made for one thing isn't good for another.
	for _, other := range []string{proofPassword, proofDelete, proofPasskey, proofSecret} {
		c = a.Challenge("acct")
		if err := a.VerifySignature(other, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, errBadSignature) {
			t.Fatalf("a sign-in's signature for %s: %v", other, err)
		}
		clk.advance(loginRetryDelay)
	}

	c = a.Challenge("acct")
	_, wrong, _ := ed25519.GenerateKey(nil)
	if err := a.VerifySignature(proofLogin, "acct", "1.2.3.4", pub, c, ed25519.Sign(wrong, proofMessage(proofLogin, c))); !errors.Is(err, errBadSignature) {
		t.Fatalf("wrong key: %v", err)
	}
	c = a.Challenge("acct")
	if err := a.VerifySignature(proofLogin, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, errThrottled) {
		t.Fatalf("straight after a failure: %v", err)
	}
	// Other accounts aren't held up.
	otherPub, otherPriv, _ := ed25519.GenerateKey(nil)
	c = a.Challenge("other")
	if err := a.VerifySignature(proofLogin, "other", "1.2.3.4", otherPub, c, ed25519.Sign(otherPriv, proofMessage(proofLogin, c))); err != nil {
		t.Fatalf("another account after this one failed: %v", err)
	}
	clk.advance(loginRetryDelay)

	c = a.Challenge("acct")
	clk.advance(challengeTTL)
	if err := a.VerifySignature(proofLogin, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, errBadChallenge) {
		t.Fatalf("expired challenge: %v", err)
	}
	if err := a.VerifySignature(proofLogin, "acct", "1.2.3.4", pub, "made-up", sign("made-up")); !errors.Is(err, errBadChallenge) {
		t.Fatalf("made-up challenge: %v", err)
	}
	if err := a.VerifySignature(proofLogin, "acct", "1.2.3.4", nil, a.Challenge("acct"), nil); !errors.Is(err, errBadSignature) {
		t.Fatalf("no key: %v", err)
	}
	clk.advance(loginRetryDelay)

	// A challenge for an address with no account never works.
	c = a.Challenge("none-x")
	if err := a.VerifySignature(proofLogin, "none-x", "1.2.3.4", nil, c, sign(c)); !errors.Is(err, errBadSignature) {
		t.Fatalf("no account: %v", err)
	}
}

func TestChallengesAreBounded(t *testing.T) {
	a, _, _ := newTestAuth()
	for range maxChallenges + 100 {
		a.Challenge("acct")
	}
	if n := len(a.challenges); n > maxChallenges {
		t.Fatalf("%d challenges kept", n)
	}
}
