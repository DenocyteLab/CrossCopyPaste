// Package relay is the Cross Copy Paste server. It holds end-to-end
// encrypted clips in memory, keeps the devices allowed to use them, and serves
// the web UI and its API. See docs/protocol.md.
//
// The relay has no kind of account of its own: one plugs in (Accounts). A
// self-hosted server's is internal/owner: one owner, with a secret.
package relay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"crosscopypaste/server/internal/auth"
	"crosscopypaste/server/internal/clips"
	"crosscopypaste/server/internal/httpapi"
	"crosscopypaste/server/internal/store"
	"crosscopypaste/server/internal/webui"
)

// Accounts is a kind of account: who they are, how one signs in, and what
// each may do. The relay does the rest (devices, clips, sessions, the web
// app), the same for every kind.
//
// What the relay checks itself: a challenge works once, for one account and
// a short while; a signature is for one purpose; routes under /api/ get the
// cross-site check; devices and sessions are found by their hashed tokens and
// handed over already checked. What a kind of account must do itself:
//   - Routes on api aren't signed in unless wrapped in SignedIn; routes on
//     device only answer under /device/.
//   - Plan's Devices of 0 means no limit: on an error, return a real limit
//     (or the error), never an empty Plan.
//   - SignedIn runs before the answer goes out: no slow work there (send
//     email in the background).
//   - SignedInAs trusts its caller: call it only once the password is
//     proved (after a passkey, SignedInWithoutKey), and never with extra
//     that has "token" or "wrappedKey".
//   - UsePasskeyChallenge returns the account the challenge was for; compare
//     it with the one that signed in.
//   - VerifySignature needs httpapi.ClientIP(r) and the right purpose;
//     FindLogin answers an address with no account with an ID no account can
//     have.
//   - Deleting an account, or changing its content key, also clears its
//     waiting clip (Clips().Clear): its rows go by foreign key, the clip
//     doesn't.
//   - Policy.Shared on a server for many people's accounts.
//   - HMAC's parts must not contain a zero byte; SetLive keeps the MinApps
//     map it's given, so don't change it afterwards.
//   - Addresses come from the connection: behind a proxy, every client is
//     one address.
type Accounts interface {
	// Attach is called once, by New: the accounts keep s, for the helpers
	// their handlers use (toolkit.go).
	Attach(s *Server) error
	// Policy is how the server behaves for this kind of account.
	Policy() Policy
	// Routes adds this kind's own routes: under /api/ to api (wrap them in
	// the Server's SignedIn as needed), and under /device to device.
	Routes(api, device *http.ServeMux)
	// FindLogin says which account someone signing in means, from what
	// /api/login/start sent ("email" is the Cloud's), and how its unlock key
	// is made: a challenge goes out for that account. On a server with
	// accounts by address, an address with none gets an account ID that
	// stands for it, and a KDF like a real one's, so the answer doesn't say
	// whether there's an account. ok is false if it answered already.
	FindLogin(w http.ResponseWriter, r *http.Request, email string) (account, kdf string, ok bool)
	// Status adds to GET /api/status. account is the signed-in account, or "".
	Status(r *http.Request, out map[string]any, account string)
	// DeviceInfo adds to GET /device, what a device learns about itself.
	DeviceInfo(d store.Device, out map[string]any)
	// Plan is what an account may do.
	Plan(account string) Plan
	// Allowed is nil if the account may do what it asks, or why not: a
	// SuspendedError, say.
	Allowed(account string) error
	// SignedIn hears that an account was signed in to, in a browser or on a
	// device (device names it), and how: "Password", "Setup code"...
	SignedIn(r *http.Request, account store.Account, device, how string)
	// Run does this kind's background work until ctx is done.
	Run(ctx context.Context)
	// Close finishes what it was doing; the server is stopping.
	Close() error
}

// Policy is how a server behaves for a kind of account.
type Policy struct {
	// Mode is the kind of server, for apps and the web app: "self-hosted"
	// or "cloud".
	Mode string
	// Shared is a server for many people's accounts (the Cloud): the log
	// names devices by ID only, never by the names people give them; and
	// as every device reaches it the same way, neither devices nor
	// browsers are told which address they reach it at.
	Shared bool
	// WrongPassword is what a wrong signature says: "that secret doesn't
	// match", "wrong email or password".
	WrongPassword string
	// Unguessable: the sign-in key comes from a secret nobody can guess (a
	// self-hosted server's, 120 random bits). Wrong tries then only wait a
	// second each: no growing waits and no caps, which a stranger could use
	// up to keep the owner out, as everyone behind a tunnel or proxy shares
	// one address.
	Unguessable bool
}

// Options configures a Server.
type Options struct {
	Store    *store.DB     // the open database; the Server closes it
	Accounts Accounts      // the kind of account
	TTL      time.Duration // how long a clip lives
	// ClipBudget is how many bytes all waiting clips may take together, so a
	// busy server can't run out of memory; 0 = no limit.
	ClipBudget int64
	CAPEM      []byte // served at /ca.crt, for devices that connect directly
	// The names and addresses in the server's own certificate: devices that
	// use one of them reach it directly, on the local network (or a VPN).
	LocalHosts []string
	Version    string
	// Apps are the apps this server's release has, by kind ("windows,macos"),
	// for their update notices (GET /api/status's "apps"): a release can
	// leave one out. "" for all of them.
	Apps string
	Logf func(format string, args ...any)
	// NotFound answers in a browser for pages that don't exist, outside the
	// web app (the Cloud's website). nil: the web app does.
	NotFound http.Handler
	// Web serves the web app (nil: the build this binary carries).
	Web http.Handler
	// MinApps is the oldest version of each kind of app the server accepts
	// (Live.MinApps; ParseMinApps reads a setting).
	MinApps map[string]string
	// Now is the clock (nil: the real one).
	Now func() time.Time
}

// Server is the HTTP side (handler.go, api.go).
type Server struct {
	refusals refusals
	clips    *clips.Store
	db       *store.DB
	auth     *auth.Auth
	accounts Accounts
	policy   Policy
	web      http.Handler
	hasWebUI bool
	live     atomic.Pointer[Live] // what can change while it runs (SetLive)
	// lastStats is the stats line last logged (by Run, every minute).
	lastStats string
	caPEM     []byte
	caSum     string // its fingerprint, for setup codes ("" without one)
	serverKey []byte
	limits    *httpapi.Limiter
	version   string
	apps      map[string]string // newestApps, worked out once
	logf      func(format string, args ...any)
	now       func() time.Time
	// The names and addresses in the server's own certificate: devices that
	// use one of them reach it directly, on the local network (or a VPN).
	localHosts []string
}

// New makes a server with the database and accounts in opts. Close it when
// done.
func New(opts Options) (*Server, error) {
	if opts.Store == nil || opts.Accounts == nil {
		return nil, errors.New("a server needs a database and a kind of account")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	s := &Server{
		clips:      clips.New(opts.TTL, opts.ClipBudget, now),
		db:         opts.Store,
		accounts:   opts.Accounts,
		policy:     opts.Accounts.Policy(),
		limits:     httpapi.NewLimiter(now),
		web:        opts.Web,
		hasWebUI:   true,
		caPEM:      opts.CAPEM,
		caSum:      certSum(opts.CAPEM),
		version:    opts.Version,
		apps:       newestApps(opts.Version, opts.Apps),
		logf:       logf,
		now:        now,
		localHosts: opts.LocalHosts,
	}
	if s.web == nil {
		web := webui.Embedded(opts.NotFound)
		s.web, s.hasWebUI = web, web.Built()
	}
	s.auth = auth.New(now, logf, s.problem)
	s.auth.Unguessable = s.policy.Unguessable
	if !s.policy.Unguessable {
		// Passwords can be guessed: the wrong tries at each account go in the
		// database too, so a restart doesn't start the count again.
		s.auth.CountFailure = func(account string) {
			if _, err := s.db.AddLoginFailure(account); err != nil && !errors.Is(err, store.ErrNotFound) {
				s.logf("error: %v", err)
			}
		}
		counts, err := s.db.LoginFailures()
		if err != nil {
			return nil, err
		}
		for _, f := range counts {
			s.auth.RestoreFailures(f.Account, f.N, f.Since)
		}
	}
	s.live.Store(&Live{TTL: opts.TTL, ClipBudget: opts.ClipBudget, MinApps: opts.MinApps})
	s.clips.OnExpired(func(account, from string, bytes int64) {
		s.problem("clip-expired", "account", account, "device", from, "bytes", bytes)
	})
	var err error
	if s.serverKey, err = s.db.ServerKey(); err != nil {
		return nil, err
	}
	if err := s.accounts.Attach(s); err != nil {
		return nil, err
	}
	return s, nil
}

// Live is what can change while the server runs (on the Cloud, settings
// kept in the database).
type Live struct {
	TTL        time.Duration // how long a clip waits
	ClipBudget int64         // bytes all waiting clips may take together; 0 = no limit
	// MinApps is the oldest version of each kind of app the server accepts,
	// by name ("android": "0.4.0"; versions.go). None: any.
	MinApps map[string]string
}

// SetLive changes what can change while the server runs. The clip store's
// new limits are for clips from then on.
func (s *Server) SetLive(l Live) {
	s.live.Store(&l)
	s.clips.SetLimits(l.TTL, l.ClipBudget)
}

// HasWebUI reports whether this build includes the web UI.
func (s *Server) HasWebUI() bool { return s.hasWebUI }

// Run saves devices' last-seen times every few seconds (rather than on every
// request), drops setup codes that lapsed every minute, and ended sessions
// every hour, until ctx is done; the accounts do their own work meanwhile.
// It logs the stats line each minute, and once more when it stops, so the
// count of clips sent has nothing missing.
func (s *Server) Run(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.accounts.Run(ctx)
	}()
	defer func() { <-done }()
	flush := time.NewTicker(10 * time.Second)
	defer flush.Stop()
	lapsed := time.NewTicker(time.Minute)
	defer lapsed.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	for {
		var err error
		select {
		case <-flush.C:
			err = s.db.Flush()
		case <-lapsed.C:
			err = s.db.PruneDevices()
			s.logStats()
		case <-prune.C:
			err = errors.Join(s.db.PruneSessions(), s.db.PruneLoginFailures())
		case <-ctx.Done():
			s.logStats()
			return
		}
		if err != nil {
			s.logf("error: %v", err)
		}
	}
}

// Close lets the accounts finish, drops the waiting clips and closes the
// database, saving what's pending. Stop serving requests first.
func (s *Server) Close() error {
	err := s.accounts.Close()
	s.clips.ClearAll()
	return errors.Join(err, s.db.Close())
}

// hmac signs values with the server key: what's kept to tell phones and
// browsers apart, and what the accounts need (HMAC).
func (s *Server) hmac(parts ...string) []byte {
	m := hmac.New(sha256.New, s.serverKey)
	for _, p := range parts {
		m.Write([]byte(p))
		m.Write([]byte{0})
	}
	return m.Sum(nil)
}
