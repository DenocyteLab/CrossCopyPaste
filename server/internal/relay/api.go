package relay

// The web UI's API. Everything but status, setup and sign-in needs a session
// cookie. The browser does all the cryptography: the server sees public keys,
// signatures, the wrapped content key, device names and ciphertext, never the
// secret, the content key or a clip.
//
//	GET    /api/status        {"mode", "setUp", "signedIn", "version", "protocol", "minApps"?, "apps"?}, once signed in {"plan", "limits", "reports"},
//	                          and what the kind of account adds (Accounts.Status)
//	POST   /api/login/start   {"email"} (not on a self-hosted server) -> {"challenge", "kdf"}
//	POST   /api/login         {"challenge", "signature"} -> {"wrappedKey"} and a session cookie;
//	                          with "device": {"name"}, an app signs in as a new device instead:
//	                          201 {"id", "name", "token", "wrappedKey"}; with "again": true, a browser that
//	                          stays signed in gets a new session: 401 if it was signed out (sessions.go)
//	POST   /api/logout
//	GET    /api/devices       {"devices": [...], "now": "..."}
//	POST   /api/devices       {"name": "...", "wrappedKey"} -> {"device": {...}, "token": "..."};
//	                          wrappedKey is the content key, wrapped with the setup code's secret
//	PATCH  /api/devices/{id}  {"name": "..."}
//	DELETE /api/devices/{id}
//	GET    /api/browsers      the browsers signed in, to list and sign out (sessions.go)
//	GET    /api/clip          {"clip": {...} or null}
//	PUT    /api/clip          {"iv": "...", "data": "...", "chars": 12}
//	DELETE /api/clip
//	POST   /api/report        a problem report; PUT /api/account/reports {"on"} turns them off (reports.go)
//
// The kind of account adds its own (Accounts.Routes): a self-hosted server's
// first run and secret (internal/owner), Cross Copy Paste Cloud's accounts.
//
// Binary values are unpadded base64url.

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"crosscopypaste/server/internal/auth"
	"crosscopypaste/server/internal/httpapi"
	"crosscopypaste/server/internal/store"
	"crosscopypaste/server/internal/useragent"
)

func (s *Server) apiHandler() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.apiStatus)
	mux.HandleFunc("POST /api/login/start", s.apiLoginStart)
	mux.HandleFunc("POST /api/login", s.apiLogin)
	mux.HandleFunc("POST /api/logout", s.apiLogout)
	mux.Handle("POST /api/key", s.signedIn(s.apiKey))
	mux.Handle("GET /api/devices", s.signedIn(s.apiDevices))
	mux.Handle("POST /api/devices", s.signedIn(s.apiAddDevice))
	mux.Handle("PATCH /api/devices/{id}", s.signedIn(s.apiRenameDevice))
	mux.Handle("DELETE /api/devices/{id}", s.signedIn(s.apiRemoveDevice))
	mux.Handle("GET /api/browsers", s.signedIn(s.apiBrowsers))
	mux.Handle("DELETE /api/browsers", s.signedIn(s.apiEndBrowsers))
	mux.Handle("DELETE /api/browsers/{id}", s.signedIn(s.apiEndBrowser))
	mux.Handle("POST /api/browsers/keep", s.signedIn(s.apiKeepBrowser))
	mux.Handle("POST /api/report", s.signedIn(s.apiReport))
	mux.Handle("PUT /api/account/reports", s.signedIn(s.apiSetReports))
	mux.Handle("GET /api/clip", s.signedIn(s.apiGetClip))
	mux.Handle("PUT /api/clip", s.signedIn(s.apiPutClip))
	mux.Handle("DELETE /api/clip", s.signedIn(s.apiDeleteClip))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpapi.Error(w, http.StatusNotFound, "no such API")
	})
	return mux
}

// browserOnly turns away cross-site requests (on top of the SameSite=Strict
// cookie) and anything but JSON bodies, which cross-site forms can't send.
func browserOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Sec-Fetch-Site") {
		case "", "same-origin", "none":
		default:
			httpapi.Error(w, http.StatusForbidden, "cross-site requests aren't allowed")
			return
		}
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			if !httpapi.IsJSON(r) {
				httpapi.Error(w, http.StatusUnsupportedMediaType, "send JSON")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// signedIn passes the account the browser is signed in to. An account that
// isn't allowed (Accounts.Allowed: a suspended one, say) gets 403.
func (s *Server) signedIn(next func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return s.signedInFor(next, false)
}

// signedInEvenSuspended is signedIn that lets a suspended account through:
// for deleting it.
func (s *Server) signedInEvenSuspended(next func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return s.signedInFor(next, true)
}

func (s *Server) signedInFor(next func(http.ResponseWriter, *http.Request, string), evenSuspended bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acct, err := s.session(r)
		if errors.Is(err, store.ErrNotFound) {
			httpapi.Error(w, http.StatusUnauthorized, "sign in first")
			return
		}
		if err != nil {
			s.unavailable(w, err)
			return
		}
		if !evenSuspended && !s.allowed(w, acct) {
			return
		}
		next(w, r, acct)
	})
}

// WrappedKeySize is a wrapped content key's: a 12-byte IV, then the 32-byte
// key encrypted with AES-256-GCM and its 16-byte tag.
const WrappedKeySize = 12 + 32 + 16

func (s *Server) apiStatus(w http.ResponseWriter, r *http.Request) {
	acct, err := s.session(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.unavailable(w, err)
		return
	}
	signedIn := err == nil
	out := map[string]any{
		"mode":     s.policy.Mode,
		"setUp":    true,
		"signedIn": signedIn,
		"version":  s.version,
		"protocol": Protocol,
	}
	if min := s.cur().MinApps; len(min) > 0 {
		out["minApps"] = min
	}
	if s.apps != nil {
		out["apps"] = s.apps
	}
	if signedIn {
		p := s.accounts.Plan(acct)
		out["plan"], out["limits"] = p.Name, p.Limits
		out["reports"] = true
		if a, err := s.db.Account(acct); err == nil {
			out["reports"] = a.Reports
		}
	} else {
		acct = ""
	}
	s.accounts.Status(r, out, acct)
	httpapi.WriteJSON(w, http.StatusOK, out)
}

// CheckKeys answers 400 unless the keys from a new account or a new secret
// look right: an Ed25519 public key and a wrapped content key.
func CheckKeys(w http.ResponseWriter, publicKey, wrappedKey []byte) bool {
	switch {
	case len(publicKey) != ed25519.PublicKeySize:
		httpapi.Error(w, http.StatusBadRequest, "publicKey must be an Ed25519 public key")
	case len(wrappedKey) != WrappedKeySize:
		httpapi.Error(w, http.StatusBadRequest, fmt.Sprintf("wrappedKey must be %d bytes", WrappedKeySize))
	default:
		return true
	}
	return false
}

// apiLoginStart hands out a sign-in challenge, with how to make the unlock
// key ("kdf"), for the account the kind of account finds (FindLogin).
func (s *Server) apiLoginStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if !httpapi.ReadJSON(w, r, &req) {
		return
	}
	if !s.policy.Unguessable && !s.limits.AllowFrom("login-ip", r, 60, time.Minute) {
		httpapi.TooManyRequests(w, time.Minute)
		return
	}
	who, kdf, ok := s.accounts.FindLogin(w, r, req.Email)
	if !ok {
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"challenge": s.auth.Challenge(who), "kdf": json.RawMessage(kdf)})
}

// SignedChallenge is a challenge from /api/login/start, signed.
type SignedChallenge struct {
	Challenge string      `json:"challenge"`
	Signature httpapi.B64 `json:"signature"`
}

// DeviceRequest is an app signing in as a new device.
type DeviceRequest struct {
	Name    string      `json:"name"`
	Install httpapi.B64 `json:"install"` // which phone it is (see installID)
}

// InstallSize is what an app says to tell its phone from others: a SHA-256.
const InstallSize = 32

// installID is how an account's devices keep which phone they are, so that a
// phone whose app is installed again takes its old place: scrambled with the
// server's key, and differently for each account. nil if the app didn't say.
func (s *Server) installID(accountID string, install []byte) []byte {
	if len(install) != InstallSize {
		return nil
	}
	return s.hmac("install", accountID, string(install))
}

func (s *Server) apiLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SignedChallenge
		Device *DeviceRequest `json:"device"`
		Again  bool           `json:"again"` // a browser that stays signed in, by itself
	}
	if !httpapi.ReadJSON(w, r, &req) {
		return
	}
	who, ok := s.auth.ChallengeAccount(req.Challenge)
	if !ok {
		s.AuthError(w, auth.ErrBadChallenge)
		return
	}
	if req.Again && req.Device == nil {
		s.signInAgain(w, r, who, req.SignedChallenge)
		return
	}
	acct, err := s.db.Account(who)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.InternalError(w, err)
		return
	}
	if err := s.auth.VerifySignature(auth.ProofLogin, who, httpapi.ClientIP(r), acct.LoginKey, req.Challenge, req.Signature); err != nil {
		s.AuthError(w, err)
		return
	}
	s.signedInAs(w, r, acct, req.Device, "Password", nil, true)
}

// signInAgain: a browser that stays signed in signs in by itself, with its own
// key (apiKeepBrowser), while its line in the list is there. It already has
// the content key, so the answer has no wrapped key.
func (s *Server) signInAgain(w http.ResponseWriter, r *http.Request, who string, req SignedChallenge) {
	signedOut := func() { httpapi.Error(w, http.StatusUnauthorized, "this browser was signed out: sign in again") }
	key, err := s.db.BrowserKey(who, s.browser(r, who, cookieValue(r, browserCookie)).Which)
	switch {
	case errors.Is(err, store.ErrNotFound):
		signedOut()
		return
	case err != nil:
		s.unavailable(w, err)
		return
	}
	if err := s.auth.VerifySignature(auth.ProofAgain, who, httpapi.ClientIP(r), key, req.Challenge, req.Signature); err != nil {
		s.AuthError(w, err)
		return
	}
	switch err := s.continueSession(w, r, who); {
	case errors.Is(err, store.ErrNotFound):
		signedOut()
	case err != nil:
		s.InternalError(w, err)
	default:
		httpapi.WriteJSON(w, http.StatusOK, s.withSuspended(who, map[string]any{}))
	}
}

// apiKey hands a signed-in browser the content key wrapped by the password,
// once it proves the password: after a sign-in that didn't give it, with a
// passkey that can't unlock. {"challenge", "signature"} → {"wrappedKey"}.
func (s *Server) apiKey(w http.ResponseWriter, r *http.Request, acct string) {
	if !s.wrappedKeyFor(w, r, acct) {
		return
	}
	// The password, proved: the browser may now choose to stay signed in, as
	// right after signing in with it (store.SignedInAgain).
	if err := s.db.SignedInAgain(sessionToken(r)); err != nil {
		s.logf("noting the unlock: %v", err)
	}
}

// deviceKey is apiKey for an app (POST /device/key).
func (s *Server) deviceKey(w http.ResponseWriter, r *http.Request, d store.Device) {
	s.wrappedKeyFor(w, r, d.AccountID)
}

// wrappedKeyFor answers with the wrapped content key once the password is
// proved; false when it wasn't (and it answered why).
func (s *Server) wrappedKeyFor(w http.ResponseWriter, r *http.Request, account string) bool {
	var req SignedChallenge
	if !httpapi.ReadJSON(w, r, &req) {
		return false
	}
	if who, ok := s.auth.ChallengeAccount(req.Challenge); !ok || who != account {
		s.AuthError(w, auth.ErrBadChallenge)
		return false
	}
	acct, err := s.db.Account(account)
	if err != nil {
		s.InternalError(w, err)
		return false
	}
	if err := s.auth.VerifySignature(auth.ProofKey, account, httpapi.ClientIP(r), acct.LoginKey, req.Challenge, req.Signature); err != nil {
		s.AuthError(w, err)
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"wrappedKey": httpapi.B64(acct.WrappedKey)})
	return true
}

// signedInAs finishes signing in: a browser gets a session cookie, an app
// (device) its own device and token. Both get what's in extra, and the content
// key wrapped by the password if withKey: only when the password was proved,
// as it would let someone guess the password offline. The kind of account
// hears of it (Accounts.SignedIn) unless how is "".
func (s *Server) signedInAs(w http.ResponseWriter, r *http.Request, acct store.Account, device *DeviceRequest, how string, extra map[string]any, withKey bool) {
	reply := func(code int, m map[string]any) {
		for k, v := range extra {
			m[k] = v
		}
		if !withKey {
			delete(m, "wrappedKey")
		}
		httpapi.WriteJSON(w, code, m)
	}
	if device == nil {
		// An account that isn't allowed (suspended) signs in only to see so
		// (and to sign out or delete it): signedIn turns the rest away.
		if err := s.startSession(w, r, acct.ID); err != nil {
			s.InternalError(w, err)
			return
		}
		if how != "" {
			s.accounts.SignedIn(r, acct, useragent.Browser(r.UserAgent()), how)
		}
		reply(http.StatusOK, s.withSuspended(acct.ID, map[string]any{"wrappedKey": httpapi.B64(acct.WrappedKey)}))
		return
	}
	if !s.allowed(w, acct.ID) {
		return
	}
	name, err := httpapi.CleanName(device.Name)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	p := s.accounts.Plan(acct.ID)
	d, token, err := s.db.AddSignedInDevice(acct.ID, name, s.installID(acct.ID, device.Install), deviceLimit(p.Devices))
	switch {
	case errors.Is(err, store.ErrTooManyDevices):
		s.problem("device-limit", "account", acct.ID, "limit", p.Devices)
		// The password was right, so the app may show which devices
		// fill the plan (it has no session to ask with).
		devices := []DeviceJSON{}
		if list, err := s.db.Devices(acct.ID); err == nil {
			for _, d := range list {
				devices = append(devices, s.DeviceJSON(d))
			}
		}
		s.tooManyDevices(w, p, devices)
		return
	case err != nil:
		s.InternalError(w, err)
		return
	}
	if how != "" {
		s.accounts.SignedIn(r, acct, d.Name, how)
	}
	w.Header().Set("Cache-Control", "no-store")
	reply(http.StatusCreated, map[string]any{"id": d.ID, "name": d.Name, "token": token, "wrappedKey": httpapi.B64(acct.WrappedKey)})
}

// withSuspended adds "suspended": true to a reply if the account is.
func (s *Server) withSuspended(account string, m map[string]any) map[string]any {
	if _, ok := errors.AsType[SuspendedError](s.accounts.Allowed(account)); ok {
		m["suspended"] = true
	}
	return m
}

func (s *Server) apiLogout(w http.ResponseWriter, r *http.Request) {
	s.endSession(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// InternalError logs err and answers 500 without its details.
// The request log's problem line says what it was (logRequests).
func (s *Server) InternalError(w http.ResponseWriter, err error) {
	if rec, ok := w.(*statusRecorder); ok {
		rec.err = err
	} else {
		s.logf("error: %v", err)
	}
	httpapi.Error(w, http.StatusInternalServerError, "something went wrong on the server: try again")
}

// AuthError answers for a failed sign-in or proof (auth's errors).
func (s *Server) AuthError(w http.ResponseWriter, err error) {
	code, msg := http.StatusBadRequest, err.Error()
	switch {
	case errors.Is(err, auth.ErrThrottled):
		wait := 2 * time.Second
		var t auth.Throttled
		if errors.As(err, &t) {
			wait = t.Wait
		}
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		code = http.StatusTooManyRequests
	case errors.Is(err, auth.ErrBadSignature):
		code = http.StatusUnauthorized
		if s.policy.WrongPassword != "" {
			msg = s.policy.WrongPassword
		}
	case errors.Is(err, auth.ErrAlreadySetUp):
		code = http.StatusConflict
	}
	httpapi.Error(w, code, msg)
}

// DeviceJSON is a device as the web app and the apps see it.
type DeviceJSON struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	App          string    `json:"app,omitempty"`
	Created      time.Time `json:"created"`
	Pending      bool      `json:"pending"`
	SetupExpires time.Time `json:"setupExpires,omitzero"`
	LastSeen     time.Time `json:"lastSeen,omitzero"`
	LastAction   string    `json:"lastAction,omitempty"`
	LastChars    int       `json:"lastChars,omitempty"`
	LastActionAt time.Time `json:"lastActionAt,omitzero"`
	Host         string    `json:"host,omitempty"`
	Via          string    `json:"via,omitempty"` // "local" or "web"
}

// logName is what the log calls a device: its name on your own server, and
// only its ID on a shared one, where names are people's own.
func (s *Server) logName(d store.Device) string {
	if s.policy.Shared {
		return d.ID
	}
	return strconv.Quote(d.Name)
}

// DeviceJSON is d as the web app and the apps see it.
func (s *Server) DeviceJSON(d store.Device) DeviceJSON {
	return DeviceJSON{
		ID: d.ID, Name: d.Name, App: d.App, Created: d.Created, Pending: d.Pending(), SetupExpires: d.SetupExpires,
		LastSeen: d.LastSeen, LastAction: d.LastAction, LastChars: d.LastChars, LastActionAt: d.LastActionAt,
		Host: d.Host, Via: s.via(d.Host),
	}
}

func (s *Server) apiDevices(w http.ResponseWriter, r *http.Request, acct string) {
	list, err := s.db.Devices(acct)
	if err != nil {
		s.InternalError(w, err)
		return
	}
	out := make([]DeviceJSON, len(list))
	for i, d := range list {
		out[i] = s.DeviceJSON(d)
	}
	// "now" lets the browser show "2 min ago" correctly even if its clock is off.
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"devices": out, "now": s.clips.Now().UTC()})
}

func (s *Server) apiAddDevice(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		Name       string      `json:"name"`
		WrappedKey httpapi.B64 `json:"wrappedKey"`
	}
	if !httpapi.ReadJSON(w, r, &req) {
		return
	}
	name, err := httpapi.CleanName(req.Name)
	if err == nil && len(req.WrappedKey) != WrappedKeySize {
		err = errors.New("the wrapped key isn't one")
	}
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	p := s.accounts.Plan(acct)
	d, token, err := s.db.AddDevice(acct, name, req.WrappedKey, deviceLimit(p.Devices))
	switch {
	case errors.Is(err, store.ErrTooManyDevices):
		s.problem("device-limit", "account", acct, "limit", p.Devices)
		s.tooManyDevices(w, p, nil)
		return
	case err != nil:
		dbError(w, s.logf, err)
		return
	}
	s.logf("device added: %s (waiting for it to connect)", s.logName(d))
	out := map[string]any{"device": s.DeviceJSON(d), "token": token}
	if s.caSum != "" && s.via(httpapi.CleanHost(r.Host)) == "local" {
		out["ca"] = s.caSum // for the setup code: the device will reach this address, with our own certificate
	}
	httpapi.WriteJSON(w, http.StatusCreated, out)
}

func (s *Server) apiRenameDevice(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		Name string `json:"name"`
	}
	if !httpapi.ReadJSON(w, r, &req) {
		return
	}
	name, err := httpapi.CleanName(req.Name)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	d, err := s.db.RenameDevice(acct, r.PathValue("id"), name)
	if err != nil {
		dbError(w, s.logf, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"device": s.DeviceJSON(d)})
}

func (s *Server) apiRemoveDevice(w http.ResponseWriter, r *http.Request, acct string) {
	id := r.PathValue("id")
	d, _ := s.db.Device(acct, id)
	if err := s.db.RemoveDevice(acct, id); err != nil {
		dbError(w, s.logf, err)
		return
	}
	s.logf("device revoked: %s", s.logName(d))
	w.WriteHeader(http.StatusNoContent)
}

// dbError answers for an error from the device list.
func dbError(w http.ResponseWriter, logf func(string, ...any), err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpapi.Error(w, http.StatusNotFound, "no such device")
	default:
		logf("error: %v", err)
		httpapi.Error(w, http.StatusInternalServerError, "something went wrong on the server: try again")
	}
}

func (s *Server) apiGetClip(w http.ResponseWriter, r *http.Request, acct string) {
	if s.unchanged(w, r, acct) {
		return
	}
	c, ok := s.clips.Get(acct)
	if !ok {
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"clip": nil})
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"clip": s.clipReply(c)})
}

func (s *Server) apiPutClip(w http.ResponseWriter, r *http.Request, acct string) {
	c, ok := s.readClip(w, r, s.accounts.Plan(acct).ClipBytes, acct, "web")
	if !ok {
		return
	}
	size := c.Size()
	c.From = "web"
	if err := s.clips.Put(acct, c); err != nil {
		s.storeFull(w, acct, "web", size)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) apiDeleteClip(w http.ResponseWriter, r *http.Request, acct string) {
	s.clips.Clear(acct)
	w.WriteHeader(http.StatusNoContent)
}
