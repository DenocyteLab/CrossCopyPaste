package relay

// First-run setup and sign-in.
//
// Setup: until the server has a login key, it prints an 8-digit setup code to
// its log. Whoever enters it in the web UI sets the login key, which proves
// they can read the log, so nobody else can claim a fresh server first.
//
// Sign-in: the server hands out a single-use challenge, and the browser signs
// it with the Ed25519 key it derives from the owner's secret ("ccopy v2
// login", docs/protocol.md). The server only holds the public key, and a
// recorded sign-in can't be replayed.
//
// Sessions (sessions.go) are random cookies, kept in the database.

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"
)

const (
	challengeTTL     = 2 * time.Minute
	maxChallenges    = 10_000 // waiting at once; more push out the oldest
	maxSetupFailures = 5      // then a new setup code is printed
	setupRetryDelay  = 2 * time.Second

	// What a signature is for: it says so, so that one made for one thing can't
	// be used for another.
	proofLogin    = "login"
	proofPassword = "change-password"
	proofDelete   = "delete-account"
	proofPasskey  = "add-passkey"
	proofSecret   = "change-secret"
	proofEmail    = "change-email"
)

// proofMessage is what's signed.
func proofMessage(purpose, challenge string) []byte {
	return []byte("ccopy v2 " + purpose + ":" + challenge)
}

var (
	ErrAlreadySetUp   = errors.New("the server is already set up")
	ErrNotSetUp       = errors.New("the server isn't set up yet")
	errWrongSetupCode = errors.New("that setup code isn't right: check the server's log")
	errBadSignature   = errors.New("that secret doesn't match")
	errBadChallenge   = errors.New("the sign-in request expired: try again")
	errThrottled      = errors.New("too many tries")
)

// throttled is errThrottled, saying for how long.
type throttled struct{ wait time.Duration }

func (t throttled) Error() string        { return "too many tries: " + waitText(t.wait) }
func (t throttled) Is(target error) bool { return target == errThrottled }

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

	setupCode       string // digits only; empty once set up
	setupFailures   int
	setupRetryAfter time.Time // no setup attempts before this, after a failure

	challenges map[string]challenge
	guard      *guard

	passkeyChallenges map[string]passkeyChallenge
}

// challenge is one handed out for signing in to an account.
type challenge struct {
	expires time.Time
	account string // an ID, or what stands for an email address with no account: it can never succeed
}

func NewAuth(now func() time.Time, logf func(string, ...any)) *Auth {
	return &Auth{now: now, logf: logf, challenges: map[string]challenge{}, guard: newGuard(), passkeyChallenges: map[string]passkeyChallenge{}}
}

// NewSetupCode makes a fresh setup code and prints it to the log.
func (a *Auth) NewSetupCode(hint string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.newSetupCodeLocked(hint)
}

func (a *Auth) newSetupCodeLocked(hint string) {
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		panic(err)
	}
	a.setupCode = fmt.Sprintf("%08d", n.Int64())
	a.setupFailures = 0
	a.logf("Setup code: %s-%s (%s)", a.setupCode[:4], a.setupCode[4:], hint)
}

// SetupDone forgets the setup code.
func (a *Auth) SetupDone() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.setupCode = ""
}

// CheckSetupCode compares a code typed in the browser with the current one.
// After maxSetupFailures wrong tries the code is replaced, so guessing
// doesn't add up.
func (a *Auth) CheckSetupCode(code string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if now.Before(a.setupRetryAfter) {
		return throttled{a.setupRetryAfter.Sub(now)}
	}
	if a.setupCode == "" {
		return ErrAlreadySetUp
	}
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		if r == ' ' || r == '-' {
			return -1
		}
		return 'x'
	}, code)
	if subtle.ConstantTimeCompare([]byte(digits), []byte(a.setupCode)) == 1 {
		return nil
	}
	a.setupRetryAfter = now.Add(setupRetryDelay)
	a.setupFailures++
	a.logf("%s", problemLine("setup-code-refused", "reason", "wrong", "tries", a.setupFailures, "of", maxSetupFailures))
	if a.setupFailures >= maxSetupFailures {
		a.newSetupCodeLocked("the old one was tried too many times")
	}
	return errWrongSetupCode
}

// Challenge returns a fresh single-use challenge for signing in to an
// account (or to what stands for an address with no account: answering it
// always fails, the same way a wrong password does).
func (a *Auth) Challenge(account string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if len(a.challenges) >= maxChallenges {
		for c, ch := range a.challenges {
			if !now.Before(ch.expires) {
				delete(a.challenges, c)
			}
		}
	}
	if len(a.challenges) >= maxChallenges {
		var oldest string
		for c, ch := range a.challenges {
			if oldest == "" || ch.expires.Before(a.challenges[oldest].expires) {
				oldest = c
			}
		}
		delete(a.challenges, oldest)
	}
	c := randomBase64URL(32)
	a.challenges[c] = challenge{expires: now.Add(challengeTTL), account: account}
	return c
}

// ChallengeAccount says which account a waiting challenge is for, without
// using it up.
func (a *Auth) ChallengeAccount(c string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ch, ok := a.challenges[c]
	if !ok || !a.now().Before(ch.expires) {
		return "", false
	}
	return ch.account, true
}

// VerifySignature checks a signed challenge: it must have been handed out
// for this account, and be signed with the account's key. The challenge is
// used up either way. After a wrong signature the client has to wait, longer
// each time (guard.go).
func (a *Auth) VerifySignature(purpose, account, client string, pub ed25519.PublicKey, challenge string, sig []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if wait := a.guard.wait(account, client, now); wait > 0 {
		return throttled{wait}
	}
	ch, ok := a.challenges[challenge]
	delete(a.challenges, challenge)
	if !ok || !now.Before(ch.expires) || ch.account != account {
		return errBadChallenge
	}
	real := len(pub) == ed25519.PublicKeySize
	if !real {
		pub = noKey
	}
	if !ed25519.Verify(pub, proofMessage(purpose, challenge), sig) || !real {
		a.guard.failed(account, client, now)
		// Past the free tries, a real account's sign-in slows down: say so.
		if wait := a.guard.wait(account, client, now); real && wait > loginRetryDelay {
			a.logf("%s", problemLine("sign-in-slowed", "account", account, "wait", wait.Round(time.Second)))
		}
		return errBadSignature
	}
	a.guard.succeeded(account, client, now)
	return nil
}

// What a passkey challenge is for.
const (
	passkeyAdd     = "add"      // adding a passkey to the account
	passkeyLogin   = "login"    // signing in (any account)
	passkeyConfirm = "confirm " // confirming a change, instead of the password; followed by which (proofPassword…)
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
	now := a.now()
	if len(a.passkeyChallenges) >= maxChallenges {
		var oldest string
		for c, ch := range a.passkeyChallenges {
			if !now.Before(ch.expires) {
				delete(a.passkeyChallenges, c)
			} else if oldest == "" || ch.expires.Before(a.passkeyChallenges[oldest].expires) {
				oldest = c
			}
		}
		if len(a.passkeyChallenges) >= maxChallenges {
			delete(a.passkeyChallenges, oldest)
		}
	}
	c := randomBase64URL(32)
	a.passkeyChallenges[c] = passkeyChallenge{expires: now.Add(passkeyChallengeTTL), purpose: purpose, account: account}
	return c
}

// UsePasskeyChallenge uses up a passkey challenge, if it's waiting and for
// purpose, and says which account it was for.
func (a *Auth) UsePasskeyChallenge(c, purpose string) (account string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ch, ok := a.passkeyChallenges[c]
	if !ok || ch.purpose != purpose {
		return "", false
	}
	delete(a.passkeyChallenges, c)
	return ch.account, a.now().Before(ch.expires)
}
