package relay

// The web UI's API. Everything but status, setup and sign-in needs a session
// cookie. The browser does all the cryptography: the server sees public keys,
// signatures, the wrapped content key, device names and ciphertext, never the
// secret, the content key or a clip.
//
//	GET    /api/status        {"mode", "setUp", "signedIn", "version"}, once signed in {"plan", "limits"};
//	                          Cloud: {"premium", "price"} too, and once signed in {"email"}
//	POST   /api/setup         {"code": "1234-5678", "publicKey", "wrappedKey"}: first run (self-hosted)
//	POST   /api/login/start   {"email"} (none when self-hosted) -> {"challenge", "kdf"}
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
//	POST   /api/secret        {"challenge", "signature" (old key), "publicKey", "wrappedKey" (new)} (self-hosted)
//
// Cross Copy Paste Cloud's accounts add more (cloud.go, passkeys.go, promos.go).
//
// Binary values are unpadded base64url.

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"crosscopypaste/server/internal/db"
	"crosscopypaste/server/internal/passkey"
)

const maxAPIBody = 16 << 10

func (s *Server) apiHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.apiStatus)
	if s.cloud {
		mux.HandleFunc("POST /api/signup", s.apiSignup)
		mux.HandleFunc("POST /api/signup/finish", s.apiSignupFinish)
		mux.HandleFunc("POST /api/reset", s.apiReset)
		mux.HandleFunc("POST /api/reset/finish", s.apiResetFinish)
		mux.Handle("POST /api/account/password", s.signedIn(s.apiChangePassword))
		mux.Handle("PUT /api/account/reports", s.signedIn(s.apiSetReports))
		mux.Handle("POST /api/account/email", s.signedIn(s.apiChangeEmail))
		mux.Handle("POST /api/account/email/again", s.signedIn(s.apiResendEmailChange))
		mux.Handle("DELETE /api/account/email", s.signedIn(s.apiCancelEmailChange))
		mux.HandleFunc("POST /api/email/confirm", s.apiConfirmEmail)
		// A suspended account's owner may still delete it.
		mux.Handle("DELETE /api/account", s.signedInEvenSuspended(s.apiDeleteAccount))
		mux.Handle("POST /api/unlock", s.signedIn(s.apiUnlockStart))
		mux.Handle("GET /api/unlock/{id}", s.signedIn(s.apiUnlockPoll))
		mux.Handle("DELETE /api/unlock/{id}", s.signedIn(s.apiUnlockCancel))
		mux.Handle("POST /api/promo", s.signedIn(s.apiPromo))
		mux.Handle("POST /api/premium", s.signedIn(s.apiPremium))
		if s.passkeys != nil {
			s.passkeyRoutes(mux)
		}
	} else {
		mux.HandleFunc("POST /api/setup", s.apiSetup)
		mux.Handle("POST /api/secret", s.signedIn(s.apiChangeSecret))
	}
	mux.HandleFunc("POST /api/login/start", s.apiLoginStart)
	mux.HandleFunc("POST /api/login", s.apiLogin)
	mux.HandleFunc("POST /api/logout", s.apiLogout)
	mux.Handle("GET /api/devices", s.signedIn(s.apiDevices))
	mux.Handle("POST /api/devices", s.signedIn(s.apiAddDevice))
	mux.Handle("PATCH /api/devices/{id}", s.signedIn(s.apiRenameDevice))
	mux.Handle("DELETE /api/devices/{id}", s.signedIn(s.apiRemoveDevice))
	mux.Handle("GET /api/browsers", s.signedIn(s.apiBrowsers))
	mux.Handle("DELETE /api/browsers", s.signedIn(s.apiEndBrowsers))
	mux.Handle("DELETE /api/browsers/{id}", s.signedIn(s.apiEndBrowser))
	mux.Handle("POST /api/browsers/keep", s.signedIn(s.apiKeepBrowser))
	mux.Handle("POST /api/report", s.signedIn(s.apiReport))
	mux.Handle("GET /api/clip", s.signedIn(s.apiGetClip))
	mux.Handle("PUT /api/clip", s.signedIn(s.apiPutClip))
	mux.Handle("DELETE /api/clip", s.signedIn(s.apiDeleteClip))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		apiError(w, http.StatusNotFound, "no such API")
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
			apiError(w, http.StatusForbidden, "cross-site requests aren't allowed")
			return
		}
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			if !isJSONBody(r) {
				apiError(w, http.StatusUnsupportedMediaType, "send JSON")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// signedIn passes the account the browser is signed in to. A suspended
// account gets 403 (see suspendedError).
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
		acct, ok := s.session(r)
		if !ok {
			apiError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		if s.cloud && !evenSuspended && !s.notSuspended(w, acct) {
			return
		}
		next(w, r, acct)
	})
}

// kdfSecret is a self-hosted account's KDF: the secret is the unlock key.
const kdfSecret = `{"type":"secret"}`

// wrappedKeySize is a wrapped content key's: a 12-byte IV, then the 32-byte
// key encrypted with AES-256-GCM and its 16-byte tag.
const wrappedKeySize = 12 + 32 + 16

// readJSON decodes a small JSON body into v, answering 400 if it can't.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAPIBody))
	if err == nil {
		err = json.Unmarshal(body, v)
	}
	if err != nil {
		apiError(w, http.StatusBadRequest, "the request isn't valid JSON")
		return false
	}
	return true
}

func (s *Server) apiStatus(w http.ResponseWriter, r *http.Request) {
	setUp := s.cloud
	if !setUp {
		_, err := s.db.OnlyAccount()
		setUp = err == nil
	}
	acct, signedIn := s.session(r)
	out := map[string]any{
		"mode":     s.mode(),
		"setUp":    setUp,
		"signedIn": signedIn,
		"version":  s.version,
	}
	if s.cloud {
		// What the plans give, for the apps' welcome and the Upgrade dialog,
		// and what Premium costs.
		if f, err := s.db.Plan(db.PlanFree); err == nil {
			out["free"] = limits{ClipBytes: f.ClipBytes, Devices: f.Devices}
		}
		if p, ok := s.premium(); ok {
			out["premium"] = p
		}
		live := s.cur()
		out["price"] = live.Price
		out["passkeys"] = s.passkeys != nil // so the sign-in page can offer them
		if live.Contact != "" {
			out["contact"] = live.Contact
		}
	}
	if signedIn {
		out["plan"], out["limits"] = s.plan(acct)
		out["reports"] = true
		if a, err := s.db.Account(acct); err == nil {
			out["reports"] = a.Reports
		}
		if s.cloud {
			if a, err := s.db.Account(acct); err == nil {
				out["email"] = a.Email
				if !a.PasswordChanged.IsZero() {
					out["passwordChanged"] = a.PasswordChanged
				}
				if !a.Suspended.IsZero() {
					out["suspended"] = true
				}
				if c, err := s.db.PendingEmailChange(a.ID); err == nil {
					out["emailChange"] = emailChangeJSON{c.NewEmail, c.Expires}
				}
				if after := s.emailChangeAfter(a); !after.IsZero() {
					out["emailChangeAfter"] = after
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code       string `json:"code"`
		PublicKey  b64    `json:"publicKey"`
		WrappedKey b64    `json:"wrappedKey"`
	}
	if !readJSON(w, r, &req) || !checkKeys(w, req.PublicKey, req.WrappedKey) {
		return
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	switch _, err := s.db.OnlyAccount(); {
	case err == nil:
		apiError(w, http.StatusConflict, ErrAlreadySetUp.Error())
		return
	case !errors.Is(err, db.ErrNotFound):
		s.internalError(w, err)
		return
	}
	if err := s.auth.CheckSetupCode(req.Code); err != nil {
		s.authError(w, err)
		return
	}
	acct, err := s.db.CreateAccount(db.Account{KDF: kdfSecret, LoginKey: req.PublicKey, WrappedKey: req.WrappedKey})
	if err != nil {
		s.internalError(w, err)
		return
	}
	s.auth.SetupDone()
	if err := s.startSession(w, r, acct.ID); err != nil {
		s.internalError(w, err)
		return
	}
	s.logf("setup finished: the server is yours; add your devices in the web UI")
	w.WriteHeader(http.StatusNoContent)
}

// checkKeys answers 400 unless the keys from a setup or a new secret look
// right: an Ed25519 public key and a wrapped content key.
func checkKeys(w http.ResponseWriter, publicKey, wrappedKey []byte) bool {
	switch {
	case len(publicKey) != ed25519.PublicKeySize:
		apiError(w, http.StatusBadRequest, "publicKey must be an Ed25519 public key")
	case len(wrappedKey) != wrappedKeySize:
		apiError(w, http.StatusBadRequest, fmt.Sprintf("wrappedKey must be %d bytes", wrappedKeySize))
	default:
		return true
	}
	return false
}

// apiLoginStart hands out a sign-in challenge, with how to make the unlock
// key ("kdf"). A self-hosted server takes no email address. On the Cloud,
// an address with no account gets an answer just like a real one.
func (s *Server) apiLoginStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !s.limits.allow("login-ip:"+clientIP(r), 60, time.Minute) {
		tooManyRequests(w, time.Minute)
		return
	}
	if !s.cloud {
		acct, ok := s.account(w)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"challenge": s.auth.Challenge(acct.ID), "kdf": json.RawMessage(acct.KDF)})
		return
	}
	email, err := cleanEmail(req.Email)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, err := s.db.AccountByEmail(email)
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeJSON(w, http.StatusOK, map[string]any{"challenge": s.auth.Challenge(s.noAccount(email)), "kdf": json.RawMessage(s.fakeKDF(email))})
	case err != nil:
		s.internalError(w, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"challenge": s.auth.Challenge(acct.ID), "kdf": json.RawMessage(acct.KDF)})
	}
}

type signedChallenge struct {
	Challenge string `json:"challenge"`
	Signature b64    `json:"signature"`
}

// deviceRequest is an app signing in as a new device.
type deviceRequest struct {
	Name    string `json:"name"`
	Install b64    `json:"install"` // which phone it is (see installID)
}

// installSize is what an app says to tell its phone from others: a SHA-256.
const installSize = 32

// installID is how an account's devices keep which phone they are, so that a
// phone whose app is installed again takes its old place: scrambled with the
// server's key, and differently for each account. nil if the app didn't say.
func (s *Server) installID(accountID string, install []byte) []byte {
	if len(install) != installSize {
		return nil
	}
	return s.hmac("install", accountID, string(install))
}

func (s *Server) apiLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		signedChallenge
		Device *deviceRequest `json:"device"`
		Again  bool           `json:"again"` // a browser that stays signed in, by itself
	}
	if !readJSON(w, r, &req) {
		return
	}
	who, ok := s.auth.ChallengeAccount(req.Challenge)
	if !ok {
		s.authError(w, errBadChallenge)
		return
	}
	acct, err := s.db.Account(who)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		s.internalError(w, err)
		return
	}
	if err := s.auth.VerifySignature(proofLogin, who, clientIP(r), acct.LoginKey, req.Challenge, req.Signature); err != nil {
		s.authError(w, err)
		return
	}
	if req.Again && req.Device == nil {
		switch err := s.continueSession(w, r, acct.ID); {
		case errors.Is(err, db.ErrNotFound):
			apiError(w, http.StatusUnauthorized, "this browser was signed out: sign in again")
		case err != nil:
			s.internalError(w, err)
		default:
			writeJSON(w, http.StatusOK, s.withSuspended(acct, map[string]any{"wrappedKey": b64(acct.WrappedKey)}))
		}
		return
	}
	s.signedInAs(w, r, acct, req.Device, "Password", nil)
}

// signedInAs finishes signing in: a browser gets a session cookie, an app
// (device) its own device and token. Both get the wrapped content key, and
// what's in extra. On the Cloud an email says so, unless how is "".
func (s *Server) signedInAs(w http.ResponseWriter, r *http.Request, acct db.Account, device *deviceRequest, how string, extra map[string]any) {
	reply := func(code int, m map[string]any) {
		for k, v := range extra {
			m[k] = v
		}
		writeJSON(w, code, m)
	}
	if device == nil {
		// A suspended account's browser signs in only to see that it's
		// suspended (and to sign out or delete it): signedIn turns the rest away.
		if err := s.startSession(w, r, acct.ID); err != nil {
			s.internalError(w, err)
			return
		}
		s.signInMail(r, acct, passkey.Browser(r.UserAgent()), how)
		reply(http.StatusOK, s.withSuspended(acct, map[string]any{"wrappedKey": b64(acct.WrappedKey)}))
		return
	}
	if !acct.Suspended.IsZero() {
		s.suspendedError(w)
		return
	}
	name, err := cleanName(device.Name)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	plan, l := s.plan(acct.ID)
	d, token, err := s.db.AddSignedInDevice(acct.ID, name, s.installID(acct.ID, device.Install), deviceLimit(l.Devices))
	switch {
	case errors.Is(err, db.ErrTooManyDevices):
		s.problem("device-limit", "account", acct.ID, "limit", l.Devices)
		// The password was right, so the app may show which devices
		// fill the plan (it has no session to ask with).
		var devices []deviceJSON
		if list, err := s.db.Devices(acct.ID); err == nil {
			for _, d := range list {
				devices = append(devices, s.toDeviceJSON(d))
			}
		}
		s.tooManyDevicesList(w, plan, l.Devices, devices)
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	s.signInMail(r, acct, d.Name, how)
	w.Header().Set("Cache-Control", "no-store")
	reply(http.StatusCreated, map[string]any{"id": d.ID, "name": d.Name, "token": token, "wrappedKey": b64(acct.WrappedKey)})
}

// withSuspended adds "suspended": true to a reply if the account is.
func (s *Server) withSuspended(acct db.Account, m map[string]any) map[string]any {
	if !acct.Suspended.IsZero() {
		m["suspended"] = true
	}
	return m
}

// account is a self-hosted server's account, or answers 409 if the server
// isn't set up yet.
func (s *Server) account(w http.ResponseWriter) (db.Account, bool) {
	acct, err := s.db.OnlyAccount()
	switch {
	case errors.Is(err, db.ErrNotFound):
		apiError(w, http.StatusConflict, ErrNotSetUp.Error())
		return db.Account{}, false
	case err != nil:
		s.internalError(w, err)
		return db.Account{}, false
	}
	return acct, true
}

func (s *Server) apiLogout(w http.ResponseWriter, r *http.Request) {
	s.endSession(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// internalError logs err and answers 500 without its details.
// The request log's problem line says what it was (logRequests).
func (s *Server) internalError(w http.ResponseWriter, err error) {
	if rec, ok := w.(*statusRecorder); ok {
		rec.err = err
	} else {
		s.logf("error: %v", err)
	}
	apiError(w, http.StatusInternalServerError, "something went wrong on the server: try again")
}

func (s *Server) authError(w http.ResponseWriter, err error) {
	code, msg := http.StatusBadRequest, err.Error()
	switch {
	case errors.Is(err, errThrottled):
		wait := 2 * time.Second
		var t throttled
		if errors.As(err, &t) {
			wait = t.wait
		}
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		code = http.StatusTooManyRequests
	case errors.Is(err, errBadSignature):
		code = http.StatusUnauthorized
		if s.cloud {
			msg = "wrong email or password"
		}
	case errors.Is(err, ErrAlreadySetUp):
		code = http.StatusConflict
	}
	apiError(w, code, msg)
}

type deviceJSON struct {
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
// only its ID on the Cloud, where names are people's own.
func (s *Server) logName(d db.Device) string {
	if s.cloud {
		return d.ID
	}
	return strconv.Quote(d.Name)
}

func (s *Server) toDeviceJSON(d db.Device) deviceJSON {
	return deviceJSON{
		ID: d.ID, Name: d.Name, App: d.App, Created: d.Created, Pending: d.Pending(), SetupExpires: d.SetupExpires,
		LastSeen: d.LastSeen, LastAction: d.LastAction, LastChars: d.LastChars, LastActionAt: d.LastActionAt,
		Host: d.Host, Via: s.via(d.Host),
	}
}

func (s *Server) apiDevices(w http.ResponseWriter, r *http.Request, acct string) {
	list, err := s.db.Devices(acct)
	if err != nil {
		s.internalError(w, err)
		return
	}
	out := make([]deviceJSON, len(list))
	for i, d := range list {
		out[i] = s.toDeviceJSON(d)
	}
	// "now" lets the browser show "2 min ago" correctly even if its clock is off.
	writeJSON(w, http.StatusOK, map[string]any{"devices": out, "now": s.store.now().UTC()})
}

func (s *Server) apiAddDevice(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		Name       string `json:"name"`
		WrappedKey b64    `json:"wrappedKey"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, err := cleanName(req.Name)
	if err == nil && len(req.WrappedKey) != wrappedKeySize {
		err = errors.New("the wrapped key isn't one")
	}
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	plan, l := s.plan(acct)
	d, token, err := s.db.AddDevice(acct, name, req.WrappedKey, deviceLimit(l.Devices))
	switch {
	case errors.Is(err, db.ErrTooManyDevices):
		s.problem("device-limit", "account", acct, "limit", l.Devices)
		s.tooManyDevices(w, plan, l.Devices)
		return
	case err != nil:
		dbError(w, s.logf, err)
		return
	}
	s.logf("device added: %s (waiting for it to connect)", s.logName(d))
	out := map[string]any{"device": s.toDeviceJSON(d), "token": token}
	if s.caSum != "" && s.via(cleanHost(r.Host)) == "local" {
		out["ca"] = s.caSum // for the setup code: the device will reach this address, with our own certificate
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) apiRenameDevice(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, err := cleanName(req.Name)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	d, err := s.db.RenameDevice(acct, r.PathValue("id"), name)
	if err != nil {
		dbError(w, s.logf, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": s.toDeviceJSON(d)})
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
	case errors.Is(err, db.ErrNotFound):
		apiError(w, http.StatusNotFound, "no such device")
	default:
		logf("error: %v", err)
		apiError(w, http.StatusInternalServerError, "something went wrong on the server: try again")
	}
}

func (s *Server) apiGetClip(w http.ResponseWriter, r *http.Request, acct string) {
	c, ok := s.store.Get(acct)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"clip": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"clip": s.clipReply(c)})
}

func (s *Server) apiPutClip(w http.ResponseWriter, r *http.Request, acct string) {
	_, l := s.plan(acct)
	c, ok := s.readClip(w, r, l.ClipBytes, acct, "web")
	if !ok {
		return
	}
	size := c.size()
	c.From = "web"
	if err := s.store.Put(acct, c); err != nil {
		s.storeFull(w, acct, "web", size)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) apiDeleteClip(w http.ResponseWriter, r *http.Request, acct string) {
	s.store.Clear(acct)
	w.WriteHeader(http.StatusNoContent)
}

// apiChangeSecret switches to a new secret. It needs a fresh signature with
// the current one, not just a session, so a stolen cookie can't take the
// server over. Devices are removed: they only know the old content key.
func (s *Server) apiChangeSecret(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		signedChallenge
		PublicKey  b64 `json:"publicKey"`
		WrappedKey b64 `json:"wrappedKey"`
	}
	if !readJSON(w, r, &req) || !checkKeys(w, req.PublicKey, req.WrappedKey) {
		return
	}
	a, err := s.db.Account(acct)
	if err != nil {
		s.internalError(w, err)
		return
	}
	if err := s.auth.VerifySignature(proofSecret, a.ID, clientIP(r), a.LoginKey, req.Challenge, req.Signature); err != nil {
		s.authError(w, err)
		return
	}
	if err := s.db.ReplaceKeys(acct, req.PublicKey, req.WrappedKey, sessionToken(r)); err != nil {
		s.internalError(w, err)
		return
	}
	s.store.Clear(acct)
	s.logf("the secret was changed: all devices were removed and other browsers signed out")
	w.WriteHeader(http.StatusNoContent)
}
