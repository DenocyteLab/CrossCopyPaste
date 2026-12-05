// Package relay is the Cross Copy Paste server, shared by its two programs:
// ccopy-server (self-hosted) and ccopy-cloud (Cross Copy Paste Cloud). It holds
// end-to-end encrypted clips in memory, keeps the devices allowed to use
// them, and serves the web UI and its API. See docs/protocol.md.
package relay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"time"

	"crosscopypaste/server/internal/db"
	mailer "crosscopypaste/server/internal/mail"
	"crosscopypaste/server/internal/passkey"
)

// DataFiles are the files a Server keeps in its data directory.
var DataFiles = db.Files

// Options configures a Server.
type Options struct {
	DataDir  string        // where the database is kept
	TTL      time.Duration // how long a clip lives
	MaxBytes int64         // the largest clip, in bytes
	// MaxDevices is how many devices a self-hosted server allows; 0 = no limit.
	MaxDevices int
	// ClipBudget is how many bytes all waiting clips may take together, so a
	// busy server can't run out of memory; 0 = no limit.
	ClipBudget int64
	CAPEM      []byte // served at /ca.crt, for devices that connect directly
	// The names and addresses in the server's own certificate: devices that
	// use one of them reach it directly, on the local network (or a VPN).
	LocalHosts []string
	Version    string
	Logf       func(format string, args ...any)

	// Cloud makes this Cross Copy Paste Cloud: accounts with email
	// addresses and plans, rather than one owner with a secret.
	Cloud bool
	// Mail sends the Cloud's account emails.
	Mail mailer.Sender
	// Price is what Premium costs once, like "$4.99" (Cloud: the web app's Upgrade).
	Price string
	// Contact is the address for questions, like "support@example.com"
	// (Cloud: named to suspended accounts and barred addresses). Optional.
	Contact string
	// Passkeys is who passkeys are made for (Cloud; nil turns them off).
	Passkeys *passkey.RP
	// NotFound answers in a browser for pages that don't exist, outside the
	// web app (Cloud: the website's). nil: the web app does.
	NotFound http.Handler
}

// New opens the server's database in opts.DataDir. Close it when done.
func New(opts Options) (*Server, error) {
	store, err := db.Open(filepath.Join(opts.DataDir, db.FileName), time.Now)
	if err != nil {
		return nil, err
	}
	web := embeddedWebUI()
	web.notFound = opts.NotFound
	s := &Server{
		cloud:      opts.Cloud,
		passkeys:   opts.Passkeys,
		limits:     newLimiter(time.Now),
		unlocks:    newUnlocks(time.Now),
		store:      NewStore(opts.TTL, opts.ClipBudget),
		db:         store,
		auth:       NewAuth(time.Now, opts.Logf),
		web:        web,
		hasWebUI:   web.index != nil,
		maxBytes:   opts.MaxBytes,
		maxDevices: opts.MaxDevices,
		caPEM:      opts.CAPEM,
		caSum:      certSum(opts.CAPEM),
		version:    opts.Version,
		logf:       opts.Logf,
		localHosts: opts.LocalHosts,
	}
	s.live.Store(&Live{Price: opts.Price, Contact: opts.Contact, TTL: opts.TTL, ClipBudget: opts.ClipBudget})
	s.store.expired = func(account, from string, bytes int64) {
		s.problem("clip-expired", "account", account, "device", from, "bytes", bytes)
	}
	if s.serverKey, err = store.ServerKey(); err != nil {
		store.Close()
		return nil, err
	}
	if opts.Cloud {
		if opts.Mail == nil {
			store.Close()
			return nil, errors.New("the Cloud needs a way to send email")
		}
		s.mailer, s.mailq = opts.Mail, make(chan mailer.Message, 1000)
		for range 4 {
			s.mailDone.Add(1)
			go s.mailWorker()
		}
	}
	return s, nil
}

// Live is what can change while the server runs. On the Cloud they're
// settings that can be kept in the database (internal/settings).
type Live struct {
	Price      string        // Premium's one-time price
	Contact    string        // the address for questions, or ""
	TTL        time.Duration // how long a clip waits
	ClipBudget int64         // bytes all waiting clips may take together; 0 = no limit
	EmailOff   map[mailer.Kind]bool
}

// SetLive changes what can change while the server runs. The clip store's
// new limits are for clips from then on.
func (s *Server) SetLive(l Live) {
	s.live.Store(&l)
	s.store.SetLimits(l.TTL, l.ClipBudget)
}

// cur is what SetLive last set.
func (s *Server) cur() Live {
	if l := s.live.Load(); l != nil {
		return *l
	}
	return Live{}
}

// StoredSettings returns the settings kept in the database (internal/settings).
func (s *Server) StoredSettings() (map[string]string, error) { return s.db.Settings() }

// HasWebUI reports whether this build includes the web UI.
func (s *Server) HasWebUI() bool { return s.hasWebUI }

// Announce logs how to finish setting the server up (with a fresh setup
// code) or, once it's set up, how many devices it has. local is the address
// to suggest. (Self-hosted only.)
func (s *Server) Announce(local string) {
	acct, err := s.db.OnlyAccount()
	switch {
	case errors.Is(err, db.ErrNotFound):
		s.auth.NewSetupCode(fmt.Sprintf("open %s, or the server's public address, to finish setup", local))
		return
	case err != nil:
		s.logf("error: %v", err)
		return
	}
	devices, _ := s.db.Devices(acct.ID)
	s.logf("set up, with %d device(s); sign in at %s or the server's public address", len(devices), local)
}

// Run saves devices' last-seen times every few seconds (rather than on every
// request), drops setup codes that lapsed every minute, and ended sessions and codes
// every hour, until ctx is done. It logs the stats line each minute, and once
// more when it stops, so the count of clips sent has nothing missing.
func (s *Server) Run(ctx context.Context) {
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
			err = errors.Join(s.db.PruneSessions(), s.db.PruneBrowsers(), s.db.PruneCodes())
		case <-ctx.Done():
			s.logStats()
			return
		}
		if err != nil {
			s.logf("error: %v", err)
		}
	}
}

// Close drops the waiting clips and closes the database, saving what's
// pending. Stop serving requests first.
func (s *Server) Close() error {
	if s.mailq != nil {
		close(s.mailq) // send what's waiting first
		done := make(chan struct{})
		go func() { s.mailDone.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			s.logf("error: emails were still being sent when the server stopped")
		}
	}
	s.store.ClearAll()
	return s.db.Close()
}
