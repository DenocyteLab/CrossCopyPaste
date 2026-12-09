// Package owner is a self-hosted server's kind of account (relay.Accounts):
// one, its owner's. It's set up on the first run with the setup code the
// server prints to its log, which proves whoever enters it can read the log,
// so nobody else can claim a fresh server first. Signing in is with a secret,
// which is the unlock key itself (docs/protocol.md, Self-hosted).
//
//	POST /api/setup   {"code": "1234-5678-9ABC", "publicKey", "wrappedKey"}: the first run
//	POST /api/secret  {"challenge", "signature" (old key), "publicKey", "wrappedKey" (new)}
package owner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"crosscopypaste/server/internal/auth"
	"crosscopypaste/server/internal/httpapi"
	"crosscopypaste/server/internal/relay"
	"crosscopypaste/server/internal/store"
)

// KDF is the owner's account's: the secret is the unlock key.
const KDF = `{"type":"secret"}`

// Options is what the owner's account may do.
type Options struct {
	MaxBytes   int64 // the largest clip, in bytes of text
	MaxDevices int   // how many devices; 0 = no limit
}

// Owner is the one account of a self-hosted server.
type Owner struct {
	opts    Options
	s       *relay.Server
	db      *store.DB
	setupMu sync.Mutex // one first run at a time
}

// New is a self-hosted server's account, with what it may do.
func New(opts Options) *Owner { return &Owner{opts: opts} }

func (o *Owner) Attach(s *relay.Server) error {
	o.s, o.db = s, s.Store()
	return nil
}

func (o *Owner) Policy() relay.Policy {
	return relay.Policy{Mode: "self-hosted", Unguessable: true}
}

func (o *Owner) Routes(api, _ *http.ServeMux) {
	api.HandleFunc("POST /api/setup", o.apiSetup)
	api.Handle("POST /api/secret", o.s.SignedIn(o.apiChangeSecret))
}

// FindLogin is the one account, or 409 if the server isn't set up yet.
func (o *Owner) FindLogin(w http.ResponseWriter, _ *http.Request, _ string) (string, string, bool) {
	acct, err := o.db.OnlyAccount()
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpapi.Error(w, http.StatusConflict, auth.ErrNotSetUp.Error())
		return "", "", false
	case err != nil:
		o.s.InternalError(w, err)
		return "", "", false
	}
	return acct.ID, acct.KDF, true
}

// Status says whether the server is set up yet.
func (o *Owner) Status(_ *http.Request, out map[string]any, _ string) {
	_, err := o.db.OnlyAccount()
	out["setUp"] = err == nil
}

func (o *Owner) DeviceInfo(store.Device, map[string]any) {}

// Plan is the "self-hosted" plan: CCOPY_MAX_BYTES and CCOPY_MAX_DEVICES.
func (o *Owner) Plan(string) relay.Plan {
	return relay.Plan{
		Name:   "self-hosted",
		Limits: relay.Limits{ClipBytes: o.opts.MaxBytes, Devices: o.opts.MaxDevices},
		Full:   fmt.Sprintf("this server allows %d devices (CCOPY_MAX_DEVICES): remove one first", o.opts.MaxDevices),
	}
}

func (o *Owner) Allowed(string) error { return nil }

func (o *Owner) SignedIn(*http.Request, store.Account, string, string) {}

func (o *Owner) Run(context.Context) {}

func (o *Owner) Close() error { return nil }

// Announce logs how to finish setting the server up (with a fresh setup
// code) or, once it's set up, how many devices it has. local is the address
// to suggest.
func (o *Owner) Announce(local string) {
	acct, err := o.db.OnlyAccount()
	switch {
	case errors.Is(err, store.ErrNotFound):
		o.s.Auth().NewSetupCode(fmt.Sprintf("open %s, or the server's public address, to finish setup", local))
		return
	case err != nil:
		o.s.Logf("error: %v", err)
		return
	}
	devices, _ := o.db.Devices(acct.ID)
	o.s.Logf("set up, with %d device(s); sign in at %s or the server's public address", len(devices), local)
}

func (o *Owner) apiSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code       string      `json:"code"`
		PublicKey  httpapi.B64 `json:"publicKey"`
		WrappedKey httpapi.B64 `json:"wrappedKey"`
	}
	if !httpapi.ReadJSON(w, r, &req) || !relay.CheckKeys(w, req.PublicKey, req.WrappedKey) {
		return
	}
	o.setupMu.Lock()
	defer o.setupMu.Unlock()
	switch _, err := o.db.OnlyAccount(); {
	case err == nil:
		httpapi.Error(w, http.StatusConflict, auth.ErrAlreadySetUp.Error())
		return
	case !errors.Is(err, store.ErrNotFound):
		o.s.InternalError(w, err)
		return
	}
	if err := o.s.Auth().CheckSetupCode(req.Code, httpapi.ClientIP(r)); err != nil {
		o.s.AuthError(w, err)
		return
	}
	acct, err := o.db.CreateAccount(store.Account{KDF: KDF, LoginKey: req.PublicKey, WrappedKey: req.WrappedKey})
	if err != nil {
		o.s.InternalError(w, err)
		return
	}
	o.s.Auth().SetupDone()
	if err := o.s.StartSession(w, r, acct.ID); err != nil {
		o.s.InternalError(w, err)
		return
	}
	o.s.Logf("setup finished: the server is yours; add your devices in the web UI")
	w.WriteHeader(http.StatusNoContent)
}

// apiChangeSecret switches to a new secret. It needs a fresh signature with
// the current one, not just a session, so a stolen cookie can't take the
// server over. Devices are removed: they only know the old content key.
func (o *Owner) apiChangeSecret(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		relay.SignedChallenge
		PublicKey  httpapi.B64 `json:"publicKey"`
		WrappedKey httpapi.B64 `json:"wrappedKey"`
	}
	if !httpapi.ReadJSON(w, r, &req) || !relay.CheckKeys(w, req.PublicKey, req.WrappedKey) {
		return
	}
	a, err := o.db.Account(acct)
	if err != nil {
		o.s.InternalError(w, err)
		return
	}
	if err := o.s.Auth().VerifySignature(auth.ProofSecret, a.ID, httpapi.ClientIP(r), a.LoginKey, req.Challenge, req.Signature); errors.Is(err, auth.ErrBadSignature) {
		// 403, not 401: the session is still good, the current secret isn't
		// (a 401 would tell the web app it was signed out).
		httpapi.Error(w, http.StatusForbidden, "that secret doesn't match")
		return
	} else if err != nil {
		o.s.AuthError(w, err)
		return
	}
	if err := o.db.ReplaceKeys(acct, KDF, req.PublicKey, req.WrappedKey, relay.SessionToken(r)); err != nil {
		o.s.InternalError(w, err)
		return
	}
	o.s.Clips().Clear(acct)
	o.s.Logf("the secret was changed: all devices were removed and other browsers signed out")
	w.WriteHeader(http.StatusNoContent)
}
