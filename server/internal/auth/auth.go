// Package auth is first-run setup and sign-in.
//
// Setup: until the server has a login key, it prints a setup code to its log:
// 12 characters, 60 random bits. Whoever enters it in the web UI sets the login key, which proves
// they can read the log, so nobody else can claim a fresh server first.
//
// Sign-in: the server hands out a single-use challenge, and the browser signs
// it with the Ed25519 key it derives from the owner's secret ("ccopy v2
// login", docs/protocol.md). The server only holds the public key, and a
// recorded sign-in can't be replayed.
package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"crosscopypaste/server/internal/httpapi"
)

// A setup code: setupCodeLen characters from Crockford's base-32 alphabet.
const (
	setupAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	setupCodeLen  = 12
)

const (
	challengeTTL    = 2 * time.Minute
	maxChallenges   = 10_000          // waiting at once; more push out the oldest
	SetupRetryDelay = 2 * time.Second // for a client, after a wrong setup code

	// What a signature is for: it says so, so that one made for one thing can't
	// be used for another.
	ProofLogin    = "login"
	ProofPassword = "change-password"
	ProofDelete   = "delete-account"
	ProofPasskey  = "add-passkey"
	ProofSecret   = "change-secret"
	ProofEmail    = "change-email"
	// ProofKey asks for the content key wrapped by the password, after a
	// sign-in that didn't give it (a passkey's).
	ProofKey = "get-key"
	// ProofAgain is signed with a browser's own key, not the account's: a
	// browser that stays signed in, signing in again.
	ProofAgain = "again"
)

// ProofMessage is what's signed.
func ProofMessage(purpose, challenge string) []byte {
	return []byte("ccopy v2 " + purpose + ":" + challenge)
}

var (
	ErrAlreadySetUp   = errors.New("the server is already set up")
	ErrNotSetUp       = errors.New("the server isn't set up yet")
	ErrWrongSetupCode = errors.New("that setup code isn't right: check the server's log")
	ErrBadSignature   = errors.New("that secret doesn't match")
	ErrBadChallenge   = errors.New("the sign-in request expired: try again")
	ErrThrottled      = errors.New("too many tries")
)

// Throttled is ErrThrottled, saying for how long.
type Throttled struct{ Wait time.Duration }

func (t Throttled) Error() string        { return "too many tries: " + waitText(t.Wait) }
func (t Throttled) Is(target error) bool { return target == ErrThrottled }

// waitText is "try again in 5 minutes", or so.
func waitText(d time.Duration) string {
	switch {
	case d <= 10*time.Second:
		return "wait a moment and try again"
	case d <= time.Minute:
		return "try again in a minute"
	case d < time.Hour:
		return fmt.Sprintf("try again in %d minutes", int(d.Round(time.Minute)/time.Minute))
	case d < 2*time.Hour:
		return "try again in an hour"
	}
	return fmt.Sprintf("try again in %d hours", int((d+30*time.Minute)/time.Hour))
}

// noKey is checked against for an account with no key, so that the answer
// takes as long as a real one's.
var noKey = func() ed25519.PublicKey {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return pub
}()

type Auth struct {
	mu   sync.Mutex
	now  func() time.Time
	logf func(string, ...any)

	setupCode  string                     // setupAlphabet only; empty once set up
	setupWaits *httpapi.Recent[time.Time] // client: no setup attempts from it before this

	challenges *table[challenge]
	guard      *guard
	// Unguessable: the key comes from a secret nobody can guess, so a right
	// signature always gets through, and wrong tries only wait
	// LoginRetryDelay (relay.Policy.Unguessable). Set it before use.
	Unguessable bool
	// CountFailure, if set, hears of each wrong signature for an account
	// that exists (not a browser's own key's), after the lock is let go: to
	// keep the count where a restart can't lose it (RestoreFailures puts it
	// back).
	CountFailure func(account string)
	problem      func(kind string, kv ...any)

	passkeyChallenges *table[passkeyChallenge]
}

// table holds the challenges waiting, at most max of them, without ever
// scanning them: each new one pushes out the one handed out max before it, if
// it's still there. That one has run out by then, unless a flood came.
type table[V any] struct {
	m    map[string]V
	made []string // the last ones handed out, a ring: made[next] is the oldest
	next int
	max  int
}

func newTable[V any](max int) *table[V] { return &table[V]{m: map[string]V{}, max: max} }

func (t *table[V]) add(key string, v V) {
	if len(t.made) < t.max {
		t.made = append(t.made, key)
	} else {
		delete(t.m, t.made[t.next])
		t.made[t.next] = key
		t.next = (t.next + 1) % t.max
	}
	t.m[key] = v
}

func (t *table[V]) get(key string) (V, bool) {
	v, ok := t.m[key]
	return v, ok
}

// take uses one up.
func (t *table[V]) take(key string) (V, bool) {
	v, ok := t.m[key]
	delete(t.m, key)
	return v, ok
}

// challenge is one handed out for signing in to an account.
type challenge struct {
	expires time.Time
	account string // an ID, or what stands for an email address with no account: it can never succeed
}

// New starts with no setup code and no challenges. logf prints the setup
// code; problem hears of sign-ins that were slowed down.
func New(now func() time.Time, logf func(string, ...any), problem func(kind string, kv ...any)) *Auth {
	return &Auth{now: now, logf: logf, problem: problem, challenges: newTable[challenge](maxChallenges), guard: newGuard(), passkeyChallenges: newTable[passkeyChallenge](maxChallenges), setupWaits: httpapi.NewRecent[time.Time](10_000)}
}

// NewSetupCode makes a fresh setup code and prints it to the log.
func (a *Auth) NewSetupCode(hint string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.newSetupCodeLocked(hint)
}

func (a *Auth) newSetupCodeLocked(hint string) {
	b := make([]byte, setupCodeLen)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = setupAlphabet[int(b[i])%len(setupAlphabet)] // 256 is a multiple of 32: no bias
	}
	a.setupCode = string(b)
	a.logf("Setup code: %s (%s)", FormatSetupCode(a.setupCode), hint)
}

// FormatSetupCode writes a setup code as people read it: 7KQM-2XPD-HN4R.
func FormatSetupCode(code string) string {
	var out []byte
	for i := 0; i < len(code); i++ {
		if i > 0 && i%4 == 0 {
			out = append(out, '-')
		}
		out = append(out, code[i])
	}
	return string(out)
}

// normalSetupCode is a typed setup code as the server keeps it: capitals,
// without spaces or dashes, and O, I and L read as 0, 1 and 1 (Crockford).
func normalSetupCode(typed string) string {
	return strings.Map(func(r rune) rune {
		switch r = unicode.ToUpper(r); {
		case r == ' ' || r == '-':
			return -1
		case r == 'O':
			return '0'
		case r == 'I' || r == 'L':
			return '1'
		}
		return r
	}, typed)
}

// SetupDone forgets the setup code.
func (a *Auth) SetupDone() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.setupCode = ""
}

// CheckSetupCode compares a code typed in the browser, from client (an
// address, httpapi.ClientIP), with the current one. The right one always
// gets through. A wrong one makes that client's next wrong ones wait
// SetupRetryDelay, so nobody can hold the owner up, not even from the same
// address (behind a tunnel, everyone's). The code stays the same until setup
// is done: 60 random bits can't be guessed, so it needs no replacing.
func (a *Auth) CheckSetupCode(code, client string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.setupCode == "" {
		return ErrAlreadySetUp
	}
	if subtle.ConstantTimeCompare([]byte(normalSetupCode(code)), []byte(a.setupCode)) == 1 {
		return nil
	}
	if after, ok := a.setupWaits.Get(client); ok && now.Before(after) {
		return Throttled{after.Sub(now)}
	}
	a.setupWaits.Set(client, now.Add(SetupRetryDelay))
	a.problem("setup-code-refused", "reason", "wrong")
	return ErrWrongSetupCode
}

// Challenge returns a fresh single-use challenge for signing in to an
// account (or to what stands for an address with no account: answering it
// always fails, the same way a wrong password does).
func (a *Auth) Challenge(account string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := httpapi.RandomBase64URL(32)
	a.challenges.add(c, challenge{expires: a.now().Add(challengeTTL), account: account})
	return c
}

// ChallengeAccount says which account a waiting challenge is for, without
// using it up.
func (a *Auth) ChallengeAccount(c string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ch, ok := a.challenges.get(c)
	if !ok || !a.now().Before(ch.expires) {
		return "", false
	}
	return ch.account, true
}

// VerifySignature checks a signed challenge: it must have been handed out
// for this account, and be signed with the account's key (for ProofAgain, the
// browser's own). The challenge is used up either way. After a wrong
// signature the client has to wait, longer each time (guard.go).
//
// A browser's own key (ProofAgain) is random, so it needs no waits: its
// proofs neither count for nor against the password's, and the account's
// daily cap doesn't hold them up.
func (a *Auth) VerifySignature(purpose, account, client string, pub ed25519.PublicKey, challenge string, sig []byte) error {
	err := a.verifySignature(purpose, account, client, pub, challenge, sig)
	if errors.Is(err, ErrBadSignature) && purpose != ProofAgain && len(pub) == ed25519.PublicKeySize && a.CountFailure != nil {
		a.CountFailure(account)
	}
	return err
}

// RestoreFailures puts back the wrong tries at an account that the database
// kept (CountFailure), when the server starts. At most accountFailures of
// them: which clients signed in before isn't kept, so a count past the cap
// would keep out everyone, the owner too. The hourly rule holds instead,
// until the count reaches the cap again.
func (a *Auth) RestoreFailures(account string, n int, since time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := failures{n: min(n, accountFailures), since: since, last: since}
	if n >= accountFailures {
		a.guard.accounts.Keep(account, f)
	} else {
		a.guard.accounts.Set(account, f)
	}
}

func (a *Auth) verifySignature(purpose, account, client string, pub ed25519.PublicKey, challenge string, sig []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	// A password waits before it's checked. A key nobody can guess (a
	// self-hosted secret, a browser's own) is checked first, and a right
	// one gets through whatever the wait: everyone behind a tunnel shares
	// one address, and others' wrong tries mustn't keep its owner out.
	ownKey := purpose == ProofAgain
	waitFirst := !a.Unguessable && !ownKey
	if waitFirst {
		if wait := a.guard.wait(account, client, now, false); wait > 0 {
			return Throttled{wait}
		}
	}
	ch, ok := a.challenges.take(challenge)
	if !ok || !now.Before(ch.expires) || ch.account != account {
		return ErrBadChallenge
	}
	real := len(pub) == ed25519.PublicKeySize
	if !real {
		pub = noKey
	}
	if ed25519.Verify(pub, ProofMessage(purpose, challenge), sig) && real {
		if !ownKey {
			a.guard.succeeded(account, client, now)
		}
		return nil
	}
	if ownKey {
		return ErrBadSignature
	}
	if !waitFirst {
		if wait := a.guard.wait(account, client, now, true); wait > 0 {
			return Throttled{wait}
		}
	}
	a.guard.failed(account, client, now, real)
	// Past the free tries, a real account's sign-in slows down: say so.
	if wait := a.guard.wait(account, client, now, a.Unguessable); real && wait > LoginRetryDelay {
		a.problem("sign-in-slowed", "account", account, "wait", wait.Round(time.Second))
	}
	return ErrBadSignature
}

// What a passkey challenge is for.
const (
	PasskeyAdd     = "add"      // adding a passkey to the account
	PasskeyLogin   = "login"    // signing in (any account)
	PasskeyConfirm = "confirm " // confirming a change, instead of the password; followed by which (ProofPassword…)
)

// passkeyChallengeTTL is a little longer than browsers are given
// (passkey.Timeout), so a slow answer still finds its challenge.
const passkeyChallengeTTL = 3 * time.Minute

type passkeyChallenge struct {
	expires time.Time
	purpose string
	account string // "" when signing in
}

// PasskeyChallenge hands out a single-use challenge for a passkey.
func (a *Auth) PasskeyChallenge(purpose, account string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := httpapi.RandomBase64URL(32)
	a.passkeyChallenges.add(c, passkeyChallenge{expires: a.now().Add(passkeyChallengeTTL), purpose: purpose, account: account})
	return c
}

// UsePasskeyChallenge uses up a passkey challenge, if it's waiting and for
// purpose, and says which account it was for.
func (a *Auth) UsePasskeyChallenge(c, purpose string) (account string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ch, ok := a.passkeyChallenges.get(c)
	if !ok || ch.purpose != purpose {
		return "", false
	}
	a.passkeyChallenges.take(c)
	return ch.account, a.now().Before(ch.expires)
}
