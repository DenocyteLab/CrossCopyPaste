package relay

// Passkeys on Cross Copy Paste Cloud (docs/protocol.md, Passkeys). The
// browser or app makes and uses the passkey; the server checks its
// signatures (internal/passkey) and keeps, per passkey, its public key and
// the content key wrapped with the passkey's PRF output, which the server
// never sees.
//
//	POST   /api/passkey/login/start    -> {"publicKey": request options}: sign in with any passkey
//	POST   /api/passkey/login          {"credential", "device"?, "browser"?} -> as /api/login, plus {"email", "kdf",
//	                                   "passkeyWrappedKey" (if the passkey can unlock),
//	                                   "browserWrappedKey" (if this browser has a key for it)}
//	POST   /api/passkey/browser        {"credentialId", "browser", "wrappedKey"} (signed in)
//	POST   /device/passkey             the same, for an app (its device token)
//	POST   /api/passkey/confirm/start  {"purpose"} -> {"publicKey": request options for the account's passkeys} (signed in)
//	GET    /api/passkeys               {"passkeys": [...], "rpId", "userId", "now"} (signed in)
//	POST   /api/passkeys/start         {"challenge", "signature"} or {"passkey"} -> {"publicKey": creation options} (signed in)
//	POST   /api/passkeys               {"credential", "wrappedKey"?} -> 201 {"passkey"} (signed in)
//	DELETE /api/passkeys/{id}          (signed in)
//
// Changing the password and deleting the account take a fresh passkey
// answer ({"passkey": credential}, from /api/passkey/confirm/start) in
// place of the password's signature.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"crosscopypaste/server/internal/db"
	mailer "crosscopypaste/server/internal/mail"
	"crosscopypaste/server/internal/passkey"
)

// maxPasskeyBody is larger than other requests': an RSA key and an
// attestation statement can take a few kilobytes.
const maxPasskeyBody = 64 << 10

func (s *Server) passkeyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/passkey/login/start", s.apiPasskeyLoginStart)
	mux.HandleFunc("POST /api/passkey/login", s.apiPasskeyLogin)
	// Even suspended: deleting the account can take a passkey.
	mux.Handle("POST /api/passkey/confirm/start", s.signedInEvenSuspended(s.apiPasskeyConfirmStart))
	mux.Handle("POST /api/passkey/browser", s.signedIn(s.apiPasskeyBrowser))
	mux.Handle("GET /api/passkeys", s.signedIn(s.apiPasskeys))
	mux.Handle("POST /api/passkeys/start", s.signedIn(s.apiAddPasskeyStart))
	mux.Handle("POST /api/passkeys", s.signedIn(s.apiAddPasskey))
	mux.Handle("DELETE /api/passkeys/{id}", s.signedIn(s.apiRemovePasskey))
}

// readPasskeyJSON is readJSON with room for a passkey's answer.
func readPasskeyJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPasskeyBody))
	if err == nil {
		err = json.Unmarshal(body, v)
	}
	if err != nil {
		apiError(w, http.StatusBadRequest, "the request isn't valid JSON")
		return false
	}
	return true
}

func credentialOf(p db.Passkey) passkey.Credential {
	return passkey.Credential{ID: p.CredentialID, PublicKey: p.PublicKey, SignCount: p.SignCount, AAGUID: p.AAGUID, Backup: p.Backup, Transports: p.Transports}
}

func credentialsOf(list []db.Passkey) []passkey.Credential {
	out := make([]passkey.Credential, len(list))
	for i, p := range list {
		out[i] = credentialOf(p)
	}
	return out
}

func (s *Server) apiPasskeyLoginStart(w http.ResponseWriter, r *http.Request) {
	if !s.limits.allow("passkey-ip:"+clientIP(r), 60, time.Minute) {
		tooManyRequests(w, time.Minute)
		return
	}
	ch := s.auth.PasskeyChallenge(passkeyLogin, "")
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": s.passkeys.RequestOptions(ch, nil)})
}

var errUnknownPasskey = "that passkey isn’t on any account: it may have been removed, or its account deleted. Sign in with your password"

// checkPasskey checks a passkey's answer to a challenge handed out for
// purpose, and returns the passkey (with its account) once it's recorded as
// used. account is who the challenge must be for ("" when signing in).
func (s *Server) checkPasskey(w http.ResponseWriter, raw json.RawMessage, purpose, account string) (db.Passkey, bool) {
	a, err := passkey.ParseAssertion(raw)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return db.Passkey{}, false
	}
	who, ok := s.auth.UsePasskeyChallenge(a.Challenge, purpose)
	if !ok || who != account {
		s.authError(w, errBadChallenge)
		return db.Passkey{}, false
	}
	p, err := s.db.PasskeyByCredential(a.CredentialID)
	switch {
	case errors.Is(err, db.ErrNotFound):
		apiError(w, http.StatusUnauthorized, errUnknownPasskey)
		return db.Passkey{}, false
	case err != nil:
		s.internalError(w, err)
		return db.Passkey{}, false
	}
	// A passkey for signing in names its account (its user handle); one
	// confirming a change must be the signed-in account's.
	if (account == "" && string(a.UserHandle) != p.AccountID) || (account != "" && p.AccountID != account) {
		apiError(w, http.StatusUnauthorized, errUnknownPasskey)
		return db.Passkey{}, false
	}
	count, err := s.passkeys.VerifyAssertion(a, a.Challenge, credentialOf(p))
	if err != nil {
		apiError(w, http.StatusUnauthorized, err.Error())
		return db.Passkey{}, false
	}
	if err := s.db.UsedPasskey(p.ID, count); err != nil {
		s.internalError(w, err)
		return db.Passkey{}, false
	}
	return p, true
}

func (s *Server) apiPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Credential json.RawMessage `json:"credential"`
		Device     *deviceRequest  `json:"device"`
		Browser    b64             `json:"browser"` // what this browser calls itself, if it has a key for this passkey
	}
	if !readPasskeyJSON(w, r, &req) {
		return
	}
	if !s.limits.allow("passkey-ip:"+clientIP(r), 60, time.Minute) {
		tooManyRequests(w, time.Minute)
		return
	}
	p, ok := s.checkPasskey(w, req.Credential, passkeyLogin, "")
	if !ok {
		return
	}
	acct, err := s.db.Account(p.AccountID)
	if err != nil {
		s.internalError(w, err)
		return
	}
	// Without PRF the passkey can't unlock the content key, so the client
	// asks for the password: the KDF and the password's wrapped key let it
	// unlock without signing in again.
	extra := map[string]any{"email": acct.Email, "kdf": json.RawMessage(acct.KDF)}
	if p.WrappedKey != nil {
		extra["passkeyWrappedKey"] = b64(p.WrappedKey)
	}
	// A browser where the password was entered before: the content key, wrapped
	// with the key it kept.
	if len(req.Browser) == browserIDSize {
		wrapped, err := s.db.UseBrowser(p.ID, req.Browser)
		switch {
		case err == nil:
			extra["browserWrappedKey"] = b64(wrapped)
		case !errors.Is(err, db.ErrNotFound):
			s.internalError(w, err)
			return
		}
	}
	s.signedInAs(w, r, acct, req.Device, "Passkey", extra)
}

// browserIDSize is what a browser calls itself: 16 random bytes.
const browserIDSize = 16

// devicePasskey is apiPasskeyBrowser for an app, which has a device token.
func (s *Server) devicePasskey(w http.ResponseWriter, r *http.Request, d db.Device) {
	s.apiPasskeyBrowser(w, r, d.AccountID)
}

// apiPasskeyBrowser keeps the content key wrapped with a key this browser has,
// after the password was entered there: {credentialId, browser, wrappedKey}.
// Next time, the passkey's sign-in gets it back (apiPasskeyLogin).
func (s *Server) apiPasskeyBrowser(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		CredentialID b64 `json:"credentialId"`
		Browser      b64 `json:"browser"`
		WrappedKey   b64 `json:"wrappedKey"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Browser) != browserIDSize || len(req.WrappedKey) != wrappedKeySize || len(req.CredentialID) == 0 {
		apiError(w, http.StatusBadRequest, "that isn't a wrapped key for a browser")
		return
	}
	switch err := s.db.AddBrowser(acct, req.CredentialID, req.Browser, req.WrappedKey); {
	case errors.Is(err, db.ErrNotFound):
		apiError(w, http.StatusNotFound, "this account has no such passkey")
	case err != nil:
		s.internalError(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) apiPasskeyConfirmStart(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		Purpose string `json:"purpose"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	switch req.Purpose {
	case proofPassword, proofDelete, proofPasskey, proofEmail:
	default:
		apiError(w, http.StatusBadRequest, "there's nothing like that to confirm")
		return
	}
	list, err := s.db.Passkeys(acct)
	if err != nil {
		s.internalError(w, err)
		return
	}
	if len(list) == 0 {
		apiError(w, http.StatusConflict, "this account has no passkeys: use the password")
		return
	}
	ch := s.auth.PasskeyChallenge(passkeyConfirm+req.Purpose, acct)
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": s.passkeys.RequestOptions(ch, credentialsOf(list))})
}

type passkeyJSON struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	CredentialID b64       `json:"credentialId"`
	Unlocks      bool      `json:"unlocks"` // it has PRF, so it opens the content key by itself
	Created      time.Time `json:"created"`
	LastUsed     time.Time `json:"lastUsed,omitzero"`
}

func toPasskeyJSON(p db.Passkey) passkeyJSON {
	return passkeyJSON{ID: p.ID, Name: p.Name, CredentialID: p.CredentialID, Unlocks: p.WrappedKey != nil, Created: p.Created, LastUsed: p.LastUsed}
}

func (s *Server) apiPasskeys(w http.ResponseWriter, r *http.Request, acct string) {
	list, err := s.db.Passkeys(acct)
	if err != nil {
		s.internalError(w, err)
		return
	}
	out := make([]passkeyJSON, len(list))
	for i, p := range list {
		out[i] = toPasskeyJSON(p)
	}
	// userId lets the browser tell the password manager which passkeys
	// still work (PublicKeyCredential.signalAllAcceptedCredentials).
	writeJSON(w, http.StatusOK, map[string]any{
		"passkeys": out,
		"rpId":     s.passkeys.ID,
		"userId":   base64.RawURLEncoding.EncodeToString([]byte(acct)),
		"now":      s.store.now().UTC(),
	})
}

// apiAddPasskeyStart hands out the options for a new passkey, after a fresh
// proof (the password's signature, or another passkey's answer): a passkey
// can sign in and unlock, so a borrowed signed-in browser mustn't be able to
// add one.
func (s *Server) apiAddPasskeyStart(w http.ResponseWriter, r *http.Request, acctID string) {
	var req proof
	if !readPasskeyJSON(w, r, &req) {
		return
	}
	acct, ok := s.recheck(w, r, acctID, proofPasskey, req)
	if !ok {
		return
	}
	list, err := s.db.Passkeys(acctID)
	if err != nil {
		s.internalError(w, err)
		return
	}
	if len(list) >= db.MaxPasskeys {
		apiError(w, http.StatusConflict, tooManyPasskeys)
		return
	}
	ch := s.auth.PasskeyChallenge(passkeyAdd, acctID)
	user := passkey.User{ID: []byte(acct.ID), Name: acct.Email}
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": s.passkeys.CreationOptions(ch, user, credentialsOf(list))})
}

var tooManyPasskeys = "this account has as many passkeys as it can: remove one first"

func (s *Server) apiAddPasskey(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		Credential json.RawMessage `json:"credential"`
		WrappedKey b64             `json:"wrappedKey"`
	}
	if !readPasskeyJSON(w, r, &req) {
		return
	}
	if req.WrappedKey != nil && len(req.WrappedKey) != wrappedKeySize {
		apiError(w, http.StatusBadRequest, "wrappedKey must be 60 bytes")
		return
	}
	ch := passkey.ChallengeOf(req.Credential)
	if who, ok := s.auth.UsePasskeyChallenge(ch, passkeyAdd); !ok || who != acct {
		s.authError(w, errBadChallenge)
		return
	}
	cred, err := s.passkeys.VerifyRegistration(req.Credential, ch)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	p, err := s.db.AddPasskey(db.Passkey{
		AccountID: acct, CredentialID: cred.ID, PublicKey: cred.PublicKey, SignCount: cred.SignCount,
		AAGUID: cred.AAGUID, Backup: cred.Backup, Transports: cred.Transports,
		Name: passkey.Name(cred, r.UserAgent()), WrappedKey: req.WrappedKey,
	})
	switch {
	case errors.Is(err, db.ErrExists):
		apiError(w, http.StatusConflict, "that passkey is already added")
		return
	case errors.Is(err, db.ErrTooManyPasskeys):
		apiError(w, http.StatusConflict, tooManyPasskeys)
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	s.logf("passkey added")
	if a, err := s.db.Account(acct); err == nil {
		s.sendMail(mailer.Message{To: a.Email, Kind: mailer.Passkey, When: s.auth.now(), Where: where(r), Name: p.Name})
	}
	writeJSON(w, http.StatusCreated, map[string]any{"passkey": toPasskeyJSON(p)})
}

func (s *Server) apiRemovePasskey(w http.ResponseWriter, r *http.Request, acct string) {
	switch err := s.db.RemovePasskey(acct, r.PathValue("id")); {
	case errors.Is(err, db.ErrNotFound):
		apiError(w, http.StatusNotFound, "no such passkey")
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
