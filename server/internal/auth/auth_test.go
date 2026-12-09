package auth

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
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

var setupCodeLine = regexp.MustCompile(`Setup code: ([0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4})`)

// lastSetupCode is the newest setup code in the log, as typed by a person.
func (l *logBuffer) lastSetupCode(t *testing.T) string {
	t.Helper()
	lines := l.all()
	for i := len(lines) - 1; i >= 0; i-- {
		if m := setupCodeLine.FindStringSubmatch(lines[i]); m != nil {
			return m[1]
		}
	}
	t.Fatalf("no setup code in the log:\n%s", l)
	return ""
}

func newTestAuth() (*Auth, *fakeClock, *logBuffer) {
	clk := newClock()
	logs := &logBuffer{}
	return New(clk.now, logs.logf, func(kind string, kv ...any) { logs.logf("problem %s %v", kind, kv) }), clk, logs
}

func TestSetupCode(t *testing.T) {
	a, clk, logs := newTestAuth()
	a.NewSetupCode("hint")
	code := logs.lastSetupCode(t)
	if !strings.Contains(logs.String(), "(hint)") {
		t.Fatalf("hint missing: %s", logs)
	}
	if err := a.CheckSetupCode("0000-0000-000X", "stranger"); !errors.Is(err, ErrWrongSetupCode) {
		t.Fatalf("wrong code: %v", err)
	}
	if err := a.CheckSetupCode("0000-0000-000Y", "stranger"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("a wrong one straight after a failure: %v", err)
	}
	// Only wrong ones wait: the right one gets through, from the same
	// address too (behind a tunnel, everyone's).
	if err := a.CheckSetupCode(code, "stranger"); err != nil {
		t.Fatalf("right code straight after a failure: %v", err)
	}
	typed := " " + strings.ToLower(strings.ReplaceAll(code, "-", " ")) + " "
	if err := a.CheckSetupCode(typed, "owner"); err != nil {
		t.Fatalf("right code, in lower case with spaces, from another client: %v", err)
	}
	clk.advance(SetupRetryDelay)
	a.SetupDone()
	if err := a.CheckSetupCode(code, "owner"); !errors.Is(err, ErrAlreadySetUp) {
		t.Fatalf("after setup: %v", err)
	}
}

// Wrong tries never replace the code: the one the owner read in the log keeps
// working. 12 characters from 32 can't be guessed.
func TestSetupCodeStays(t *testing.T) {
	a, clk, logs := newTestAuth()
	a.NewSetupCode("hint")
	code := logs.lastSetupCode(t)
	if len(code) != 14 || strings.Trim(code, setupAlphabet+"-") != "" {
		t.Fatalf("code %q", code)
	}
	for i := range 50 {
		clk.advance(SetupRetryDelay)
		if err := a.CheckSetupCode("AAAA-AAAA-AAA"+string(setupAlphabet[i%len(setupAlphabet)]), "stranger"); !errors.Is(err, ErrWrongSetupCode) && code != "AAAA-AAAA-AAA"+string(setupAlphabet[i%len(setupAlphabet)]) {
			t.Fatal(err)
		}
	}
	if logs.lastSetupCode(t) != code {
		t.Fatal("the code was replaced")
	}
	// O, I and L are read as 0, 1 and 1.
	if err := a.CheckSetupCode(strings.NewReplacer("0", "O", "1", "I").Replace(code), "owner"); err != nil {
		t.Fatalf("the code with O for 0 and I for 1: %v", err)
	}
}

func TestLoginSignature(t *testing.T) {
	a, clk, _ := newTestAuth()
	pub, priv, _ := ed25519.GenerateKey(nil)
	sign := func(c string) []byte { return ed25519.Sign(priv, ProofMessage(ProofLogin, c)) }

	c := a.Challenge("acct")
	if who, ok := a.ChallengeAccount(c); !ok || who != "acct" {
		t.Fatalf("ChallengeAccount: %q %v", who, ok)
	}
	if err := a.VerifySignature(ProofLogin, "acct", "1.2.3.4", pub, c, sign(c)); err != nil {
		t.Fatalf("good signature: %v", err)
	}
	if err := a.VerifySignature(ProofLogin, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, ErrBadChallenge) {
		t.Fatalf("challenge reused: %v", err)
	}
	if _, ok := a.ChallengeAccount(c); ok {
		t.Fatal("a used challenge is still waiting")
	}

	// A challenge only works for the account it was handed out for.
	c = a.Challenge("other")
	if err := a.VerifySignature(ProofLogin, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, ErrBadChallenge) {
		t.Fatalf("another account's challenge: %v", err)
	}

	// A signature made for one thing isn't good for another.
	for _, other := range []string{ProofPassword, ProofDelete, ProofPasskey, ProofSecret} {
		c = a.Challenge("acct")
		if err := a.VerifySignature(other, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("a sign-in's signature for %s: %v", other, err)
		}
		clk.advance(LoginRetryDelay)
	}

	c = a.Challenge("acct")
	_, wrong, _ := ed25519.GenerateKey(nil)
	if err := a.VerifySignature(ProofLogin, "acct", "1.2.3.4", pub, c, ed25519.Sign(wrong, ProofMessage(ProofLogin, c))); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("wrong key: %v", err)
	}
	c = a.Challenge("acct")
	if err := a.VerifySignature(ProofLogin, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, ErrThrottled) {
		t.Fatalf("straight after a failure: %v", err)
	}
	// Other accounts aren't held up.
	otherPub, otherPriv, _ := ed25519.GenerateKey(nil)
	c = a.Challenge("other")
	if err := a.VerifySignature(ProofLogin, "other", "1.2.3.4", otherPub, c, ed25519.Sign(otherPriv, ProofMessage(ProofLogin, c))); err != nil {
		t.Fatalf("another account after this one failed: %v", err)
	}
	clk.advance(LoginRetryDelay)

	c = a.Challenge("acct")
	clk.advance(challengeTTL)
	if err := a.VerifySignature(ProofLogin, "acct", "1.2.3.4", pub, c, sign(c)); !errors.Is(err, ErrBadChallenge) {
		t.Fatalf("expired challenge: %v", err)
	}
	if err := a.VerifySignature(ProofLogin, "acct", "1.2.3.4", pub, "made-up", sign("made-up")); !errors.Is(err, ErrBadChallenge) {
		t.Fatalf("made-up challenge: %v", err)
	}
	if err := a.VerifySignature(ProofLogin, "acct", "1.2.3.4", nil, a.Challenge("acct"), nil); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("no key: %v", err)
	}
	clk.advance(LoginRetryDelay)

	// A challenge for an address with no account never works.
	c = a.Challenge("none-x")
	if err := a.VerifySignature(ProofLogin, "none-x", "1.2.3.4", nil, c, sign(c)); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("no account: %v", err)
	}
}

// However many come, at most maxChallenges wait, and a new one pushes out
// the oldest, without scanning them.
func TestChallengesAreBounded(t *testing.T) {
	a, _, _ := newTestAuth()
	first, second := a.Challenge("acct"), a.Challenge("acct")
	firstKey, secondKey := a.PasskeyChallenge(PasskeyLogin, ""), a.PasskeyChallenge(PasskeyLogin, "")
	for range maxChallenges - 1 {
		a.Challenge("acct")
		a.PasskeyChallenge(PasskeyLogin, "")
	}
	if _, ok := a.ChallengeAccount(first); ok {
		t.Fatal("the oldest challenge is still waiting")
	}
	if _, ok := a.ChallengeAccount(second); !ok {
		t.Fatal("the next oldest was pushed out too")
	}
	if _, ok := a.UsePasskeyChallenge(firstKey, PasskeyLogin); ok {
		t.Fatal("the oldest passkey challenge is still waiting")
	}
	if _, ok := a.UsePasskeyChallenge(secondKey, PasskeyLogin); !ok {
		t.Fatal("the next oldest passkey challenge was pushed out too")
	}
	for range 3 * maxChallenges {
		a.Challenge("acct")
		a.PasskeyChallenge(PasskeyLogin, "")
	}
	if n, m := len(a.challenges.m), len(a.passkeyChallenges.m); n > maxChallenges || m > maxChallenges {
		t.Fatalf("%d and %d challenges kept", n, m)
	}
	if n := len(a.challenges.made); n != maxChallenges {
		t.Fatalf("%d remembered", n)
	}
}

// With a secret nobody can guess, the right one gets through however many
// wrong ones come from the same address (behind a tunnel, everyone's); only
// wrong ones wait.
func TestUnguessableRightSecretGetsThrough(t *testing.T) {
	a, _, _ := newTestAuth()
	a.Unguessable = true
	pub, priv, _ := ed25519.GenerateKey(nil)
	_, wrong, _ := ed25519.GenerateKey(nil)
	try := func(k ed25519.PrivateKey) error {
		c := a.Challenge("owner")
		return a.VerifySignature(ProofLogin, "owner", "tunnel", pub, c, ed25519.Sign(k, ProofMessage(ProofLogin, c)))
	}
	for i := range 20 {
		if err := try(wrong); !errors.Is(err, ErrBadSignature) && !errors.Is(err, ErrThrottled) {
			t.Fatalf("wrong: %v", err)
		}
		if err := try(wrong); !errors.Is(err, ErrThrottled) {
			t.Fatalf("a wrong one straight after a wrong one: %v", err)
		}
		if err := try(priv); err != nil {
			t.Fatalf("try %d: the right secret straight after wrong ones: %v", i, err)
		}
	}
}

// A browser's own key ("again") neither counts for nor against the
// password: it doesn't clear the waits after wrong passwords, a wrong one
// isn't counted, and the account's cap doesn't hold it up.
func TestAgainSkipsTheGuard(t *testing.T) {
	a, clk, _ := newTestAuth()
	pub, priv, _ := ed25519.GenerateKey(nil)
	own, ownPriv, _ := ed25519.GenerateKey(nil)
	_, wrong, _ := ed25519.GenerateKey(nil)
	counted := 0
	a.CountFailure = func(string) { counted++ }
	login := func(k ed25519.PrivateKey, client string) error {
		c := a.Challenge("acct")
		return a.VerifySignature(ProofLogin, "acct", client, pub, c, ed25519.Sign(k, ProofMessage(ProofLogin, c)))
	}
	again := func(k ed25519.PrivateKey, client string) error {
		c := a.Challenge("acct")
		return a.VerifySignature(ProofAgain, "acct", client, own, c, ed25519.Sign(k, ProofMessage(ProofAgain, c)))
	}

	for range FreeTries {
		if err := login(wrong, "c1"); !errors.Is(err, ErrBadSignature) {
			t.Fatal(err)
		}
		clk.advance(LoginRetryDelay)
	}
	if err := again(ownPriv, "c1"); err != nil {
		t.Fatalf("again, while the password waits: %v", err)
	}
	if err := login(priv, "c1"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("after again, the password: %v", err)
	}
	if counted != FreeTries {
		t.Fatalf("counted %d", counted)
	}
	for range 3 {
		if err := again(wrong, "c2"); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("a wrong again: %v", err)
		}
	}
	if counted != FreeTries {
		t.Fatalf("a wrong again was counted: %d", counted)
	}
	if err := again(ownPriv, "c2"); err != nil {
		t.Fatalf("again after wrong agains: %v", err)
	}

	// At the account's cap, again still works from a new address, and
	// doesn't make that address one the password may be tried from.
	for i := range accountFailuresMax {
		a.guard.failed("acct", fmt.Sprint("bot", i), clk.now(), true)
	}
	if err := again(ownPriv, "new"); err != nil {
		t.Fatalf("again at the cap: %v", err)
	}
	if err := login(priv, "new"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("the password at the cap, after again: %v", err)
	}
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

// From docs/protocol.md, Test vectors.
const (
	vecChallenge    = "test-challenge"
	v2Challenge     = "ccopy v2 login:test-challenge"
	v2SelfPublicKey = "cfgtw4MdXYDh4yXq11_wsHT1djeonaB7x0tHXef80Rg"
	v2SelfSignature = "I6jOGwe6hP3-MMrrSb-bFb3z7d2ijI5gCgApey2wOGLnhZO8s4iP63TdVs-jl-2Hmf2-XKAJ5DMWDIiaRpW5CQ"
)

// The server accepts the vector's signature, so a client that matches the
// vectors can sign in.
func TestServerAcceptsVectorSignature(t *testing.T) {
	a, _, _ := newTestAuth()
	pub, _ := base64.RawURLEncoding.DecodeString(v2SelfPublicKey)
	sig, _ := base64.RawURLEncoding.DecodeString(v2SelfSignature)
	a.challenges.add(vecChallenge, challenge{expires: a.now().Add(challengeTTL), account: "acct"})
	if err := a.VerifySignature(ProofLogin, "acct", "1.2.3.4", pub, vecChallenge, sig); err != nil {
		t.Fatal(err)
	}
	if got := string(ProofMessage(ProofLogin, vecChallenge)); got != v2Challenge {
		t.Fatalf("the server signs %q", got)
	}
}
