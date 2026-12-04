package relay

// Cross Copy Paste Cloud: accounts with an email address and a password
// (docs/protocol.md, Accounts). The browser or app does the cryptography;
// the server sees the address, the KDF's salt and parameters, the public
// sign-in key and the wrapped content key, never the password.
//
//	POST   /api/signup            {"email"} -> 202, always: a code by email, or "you already have an account"
//	POST   /api/signup/finish     {"email", "code", "kdf", "publicKey", "wrappedKey", "device"?} -> as for /api/login
//	POST   /api/reset             {"email"} -> 202, always: a code by email if the address has an account
//	POST   /api/reset/finish      {"email", "code", "kdf", "publicKey", "wrappedKey", "device"?} -> as for /api/login
//	POST   /api/account/password  {"challenge", "signature" (current key), "kdf", "publicKey", "wrappedKey"} (signed in)
//	DELETE /api/account           {"challenge", "signature"} (signed in)
//
// Instead of the signature, those two also take {"passkey"}: a fresh answer
// from one of the account's passkeys (passkeys.go).
//
// Nothing here tells whether an address has an account: sign-up and reset
// answer the same either way, and signing in to an address without one
// fails like a wrong password.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"crosscopypaste/server/internal/db"
	mailer "crosscopypaste/server/internal/mail"
)

const (
	codeTTL     = 15 * time.Minute
	maxEmailLen = 254
)

// Argon2id parameters (docs/protocol.md, The unlock key): the defaults, and
// what's allowed.
const (
	kdfM, kdfT, kdfP = 65536, 3, 4
	kdfMaxM          = 262144
	kdfMaxT          = 4
	kdfMaxP          = 16
	kdfSaltSize      = 16
)

// argonKDF is how a Cloud account's unlock key is made.
type argonKDF struct {
	Type string `json:"type"`
	Salt b64    `json:"salt"`
	M    int    `json:"m"`
	T    int    `json:"t"`
	P    int    `json:"p"`
}

var errBadKDF = fmt.Errorf("kdf must be {\"type\": \"argon2id\", \"salt\": %d bytes, \"m\": %d to %d, \"t\": %d to %d, \"p\": %d to %d}",
	kdfSaltSize, kdfM, kdfMaxM, kdfT, kdfMaxT, kdfP, kdfMaxP)

// parseKDF checks a KDF from a client and returns it in the server's own
// words (so every account's looks the same).
func parseKDF(raw json.RawMessage) (string, error) {
	var k argonKDF
	if err := json.Unmarshal(raw, &k); err != nil {
		return "", errBadKDF
	}
	if k.Type != "argon2id" || len(k.Salt) != kdfSaltSize || k.M < kdfM || k.M > kdfMaxM || k.T < kdfT || k.T > kdfMaxT || k.P < kdfP || k.P > kdfMaxP {
		return "", errBadKDF
	}
	b, err := json.Marshal(k)
	return string(b), err
}

// fakeKDF is what signing in to an address with no account is told: like a
// real account's, with a salt that's always the same for that address.
func (s *Server) fakeKDF(email string) string {
	salt := s.hmac("kdf salt", email)[:kdfSaltSize]
	b, _ := json.Marshal(argonKDF{Type: "argon2id", Salt: salt, M: kdfM, T: kdfT, P: kdfP})
	return string(b)
}

// noAccount stands for an address with no account where an account's ID would
// be: always the same for that address, and nobody else's.
func (s *Server) noAccount(email string) string {
	return "none-" + base64.RawURLEncoding.EncodeToString(s.hmac("no account", email)[:16])
}

// hmac signs values with the server key.
func (s *Server) hmac(parts ...string) []byte {
	m := hmac.New(sha256.New, s.serverKey)
	for _, p := range parts {
		m.Write([]byte(p))
		m.Write([]byte{0})
	}
	return m.Sum(nil)
}

func (s *Server) codeHash(email, purpose, code string) []byte {
	return s.hmac("email code", purpose, email, code)
}

// newCode is 6 random digits.
func newCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%06d", n.Int64())
}

var errBadEmail = errors.New("that isn't an email address")

// CleanEmail tidies an email address the way it's stored (for commands
// that work on the database).
func CleanEmail(s string) (string, error) { return cleanEmail(s) }

// cleanEmail tidies an email address the way it's stored: no spaces around
// it, lower case.
func cleanEmail(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s || len(s) > maxEmailLen || !strings.Contains(s[strings.LastIndex(s, "@"):], ".") {
		return "", errBadEmail
	}
	return s, nil
}

// sendMail queues an email. It's sent in the background, so how long a
// request takes doesn't tell whether an address has an account. An email
// that's turned off (Live.EmailOff) isn't sent.
func (s *Server) sendMail(m mailer.Message) {
	if s.cur().EmailOff[m.Kind] {
		return
	}
	select {
	case s.mailq <- m:
	default:
		s.logf("error: too many emails waiting; one wasn't sent")
	}
}

// mailWorker sends queued emails until the queue is closed.
func (s *Server) mailWorker() {
	defer s.mailDone.Done()
	for m := range s.mailq {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		if err := s.mailer.Send(ctx, m); err != nil {
			s.problem("email-failed", "email", m.Kind, "error", mailer.Masked(err.Error(), m.To))
		}
		cancel()
	}
}

// signInMail tells an account's owner that it was signed in to (or a device
// was added with a setup code): on which device, and how.
func (s *Server) signInMail(r *http.Request, acct db.Account, device, how string) {
	// So many that nobody could use them: not a reason to fill a mailbox.
	if !s.cloud || how == "" || !s.limits.allow("sign-in-mail:"+acct.ID, 30, time.Hour) {
		return
	}
	s.sendMail(mailer.Message{To: acct.Email, Kind: mailer.SignIn, When: s.auth.now(), Name: device, Where: where(r), How: how})
}

// emailLimit says whether another code may be emailed to an address: one a
// minute, five an hour.
func (s *Server) emailLimit(w http.ResponseWriter, r *http.Request, purpose, email string) bool {
	switch {
	case !s.limits.allow("email-ip:"+clientIP(r), 20, time.Hour):
		tooManyRequests(w, time.Hour)
	case !s.limits.allow("email-minute:"+purpose+":"+email, 1, time.Minute):
		tooManyRequests(w, time.Minute)
	case !s.limits.allow("email-hour:"+purpose+":"+email, 5, time.Hour):
		tooManyRequests(w, time.Hour)
	default:
		return true
	}
	return false
}

func (s *Server) apiSignup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	email, err := cleanEmail(req.Email)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.emailLimit(w, r, db.CodeSignup, email) {
		return
	}
	_, err = s.db.AccountByEmail(email)
	barred := false
	if errors.Is(err, db.ErrNotFound) {
		barred, err = s.db.Barred(email)
		if err == nil && !barred {
			err = db.ErrNotFound
		}
	}
	switch {
	case err == nil && barred:
		// It looks the same as sending a code: only the address learns.
		s.noCode(email, db.CodeSignup)
		s.sendMail(mailer.Message{To: email, Kind: mailer.Barred, Contact: s.cur().Contact})
	case err == nil:
		s.noCode(email, db.CodeSignup)
		s.sendMail(mailer.Message{To: email, Kind: mailer.Exists})
	case errors.Is(err, db.ErrNotFound):
		code := newCode()
		if err := s.db.SetCode(email, db.CodeSignup, s.codeHash(email, db.CodeSignup, code), codeTTL); err != nil {
			s.internalError(w, err)
			return
		}
		s.sendMail(mailer.Message{To: email, Kind: mailer.Confirm, Code: code})
	default:
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{})
}

func (s *Server) apiReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	email, err := cleanEmail(req.Email)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.emailLimit(w, r, db.CodeReset, email) {
		return
	}
	switch _, err := s.db.AccountByEmail(email); {
	case err == nil:
		code := newCode()
		if err := s.db.SetCode(email, db.CodeReset, s.codeHash(email, db.CodeReset, code), codeTTL); err != nil {
			s.internalError(w, err)
			return
		}
		s.sendMail(mailer.Message{To: email, Kind: mailer.Reset, Code: code})
	case errors.Is(err, db.ErrNotFound):
		s.noCode(email, db.CodeReset)
	default:
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{})
}

// noCode does what sending a code does in the database, for an address that
// gets none: with one nobody can have, so that both look and take the same.
func (s *Server) noCode(email, purpose string) {
	if err := s.db.SetCode(email, purpose, randomBytes(sha256.Size), codeTTL); err != nil {
		s.logf("error: %v", err)
	}
}

// newKeys is what a client sends when it sets a password: the KDF it used,
// the public sign-in key and the content key wrapped.
type newKeys struct {
	KDF        json.RawMessage `json:"kdf"`
	PublicKey  b64             `json:"publicKey"`
	WrappedKey b64             `json:"wrappedKey"`
}

// check answers 400 unless the keys look right, and returns the KDF in the
// server's words.
func (k newKeys) check(w http.ResponseWriter) (string, bool) {
	kdf, err := parseKDF(k.KDF)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return "", false
	}
	return kdf, checkKeys(w, k.PublicKey, k.WrappedKey)
}

// codeRequest is finishing a sign-up or a reset: the code from the email
// and the new password's keys.
type codeRequest struct {
	Email string `json:"email"`
	Code  string `json:"code"`
	newKeys
	Device *deviceRequest `json:"device"`
}

// useCode checks the code from the email, answering 400 if it's wrong (each
// wrong one counts against it).
func (s *Server) useCode(w http.ResponseWriter, r *http.Request, req *codeRequest, purpose string) (string, bool) {
	email, err := cleanEmail(req.Email)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return "", false
	}
	if !s.limits.allow("code-ip:"+clientIP(r), 30, time.Hour) {
		tooManyRequests(w, time.Hour)
		return "", false
	}
	code := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, req.Code)
	switch err := s.db.UseCode(email, purpose, s.codeHash(email, purpose, code)); {
	case errors.Is(err, db.ErrTooManyCodes):
		w.Header().Set("Retry-After", "3600")
		apiError(w, http.StatusTooManyRequests, "too many wrong codes for this address: try again tomorrow")
		return "", false
	case errors.Is(err, db.ErrWrongCode):
		apiError(w, http.StatusBadRequest, "that code isn't right, or it expired: check the email, or ask for a new one")
		return "", false
	case err != nil:
		s.internalError(w, err)
		return "", false
	}
	return email, true
}

func (s *Server) apiSignupFinish(w http.ResponseWriter, r *http.Request) {
	var req codeRequest
	if !readJSON(w, r, &req) {
		return
	}
	kdf, ok := req.newKeys.check(w)
	if !ok {
		return
	}
	email, ok := s.useCode(w, r, &req, db.CodeSignup)
	if !ok {
		return
	}
	// Barred since the code was sent.
	switch barred, err := s.db.Barred(email); {
	case err != nil:
		s.internalError(w, err)
		return
	case barred:
		apiError(w, http.StatusBadRequest, "that code isn't right, or it expired: check the email, or ask for a new one")
		return
	}
	acct, err := s.db.CreateAccount(db.Account{Email: email, KDF: kdf, LoginKey: req.PublicKey, WrappedKey: req.WrappedKey, Plan: db.PlanFree})
	switch {
	case errors.Is(err, db.ErrExists):
		apiError(w, http.StatusConflict, "this address already has an account: sign in instead")
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	s.logf("account created")
	s.signedInAs(w, r, acct, req.Device, "", nil)
}

func (s *Server) apiResetFinish(w http.ResponseWriter, r *http.Request) {
	var req codeRequest
	if !readJSON(w, r, &req) {
		return
	}
	kdf, ok := req.newKeys.check(w)
	if !ok {
		return
	}
	email, ok := s.useCode(w, r, &req, db.CodeReset)
	if !ok {
		return
	}
	acct, err := s.db.AccountByEmail(email)
	if err == nil && !acct.Suspended.IsZero() {
		// The code proved the address, so its owner may learn why.
		s.suspendedError(w)
		return
	}
	if err == nil {
		err = s.db.ResetKeys(acct.ID, kdf, req.PublicKey, req.WrappedKey)
	}
	switch {
	case errors.Is(err, db.ErrNotFound): // deleted since the code was sent
		apiError(w, http.StatusBadRequest, "that code isn't right, or it expired: check the email, or ask for a new one")
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	s.store.Clear(acct.ID) // sealed with the old content key
	acct.KDF, acct.LoginKey, acct.WrappedKey = kdf, req.PublicKey, req.WrappedKey
	s.sendMail(mailer.Message{To: email, Kind: mailer.Changed, When: s.auth.now(), Where: where(r), WasReset: true})
	s.signedInAs(w, r, acct, req.Device, "", nil)
}

// apiChangePassword sets a new password. It needs a fresh signature with the
// current one, not just a session, so a stolen cookie can't take the
// account over. The content key stays (wrapped again), so devices carry on.
func (s *Server) apiChangePassword(w http.ResponseWriter, r *http.Request, acctID string) {
	var req struct {
		proof
		newKeys
	}
	if !readPasskeyJSON(w, r, &req) {
		return
	}
	kdf, ok := req.newKeys.check(w)
	if !ok {
		return
	}
	acct, ok := s.recheck(w, r, acctID, proofPassword, req.proof)
	if !ok {
		return
	}
	if err := s.db.ChangeKeys(acct.ID, kdf, req.PublicKey, req.WrappedKey, sessionToken(r)); err != nil {
		s.internalError(w, err)
		return
	}
	s.sendMail(mailer.Message{To: acct.Email, Kind: mailer.Changed, When: s.auth.now(), Where: where(r)})
	w.WriteHeader(http.StatusNoContent)
}

// apiDeleteAccount deletes the account, with its devices. Like changing the
// password, it needs a fresh signature.
func (s *Server) apiDeleteAccount(w http.ResponseWriter, r *http.Request, acctID string) {
	var req proof
	if !readPasskeyJSON(w, r, &req) {
		return
	}
	acct, ok := s.recheck(w, r, acctID, proofDelete, req)
	if !ok {
		return
	}
	if err := s.db.DeleteAccount(acct.ID); err != nil {
		s.internalError(w, err)
		return
	}
	s.store.Clear(acct.ID)
	s.endSession(w, r)
	s.logf("account deleted")
	// A suspended account's address is barred now (db.DeleteAccount).
	barred := !acct.Suspended.IsZero()
	s.sendMail(mailer.Message{To: acct.Email, Kind: mailer.Deleted, Barred: barred, Contact: s.cur().Contact})
	w.WriteHeader(http.StatusNoContent)
}

// deviceDeleteAccount is an app deleting its account (the App Store asks
// for that in the app). Apps have no session, so the device's token stands in
// for one, and the fresh signature proves the password, as on the web.
func (s *Server) deviceDeleteAccount(w http.ResponseWriter, r *http.Request, d db.Device) {
	s.apiDeleteAccount(w, r, d.AccountID)
}

// proof is what changing the password or deleting the account takes, on
// top of being signed in: a fresh signature from the password's key, or a
// fresh answer from one of the account's passkeys.
type proof struct {
	signedChallenge
	Passkey json.RawMessage `json:"passkey"`
}

// recheck checks a fresh proof from a signed-in account, made for this purpose.
func (s *Server) recheck(w http.ResponseWriter, r *http.Request, acctID, purpose string, signed proof) (db.Account, bool) {
	acct, err := s.db.Account(acctID)
	if err != nil {
		s.internalError(w, err)
		return db.Account{}, false
	}
	if len(signed.Passkey) > 0 && string(signed.Passkey) != "null" {
		if s.passkeys == nil {
			apiError(w, http.StatusBadRequest, "passkeys aren't turned on here")
			return db.Account{}, false
		}
		if _, ok := s.checkPasskey(w, signed.Passkey, passkeyConfirm+purpose, acct.ID); !ok {
			return db.Account{}, false
		}
		return acct, true
	}
	if err := s.auth.VerifySignature(purpose, acct.ID, clientIP(r), acct.LoginKey, signed.Challenge, signed.Signature); err != nil {
		if errors.Is(err, errBadSignature) {
			// 403, not 401: the session is fine, the password isn't. (A 401
			// would tell clients to sign in again.)
			apiError(w, http.StatusForbidden, "wrong password")
			return db.Account{}, false
		}
		s.authError(w, err)
		return db.Account{}, false
	}
	return acct, true
}

// where says what made a change, for the "your password was changed" email.
func where(r *http.Request) string {
	app, _, _ := strings.Cut(cleanApp(r.Header.Get("X-Ccopy-App")), "/")
	switch app {
	case "android":
		return "Cross Copy Paste for Android"
	case "ios":
		return "Cross Copy Paste for iPhone"
	case "macos":
		return "Cross Copy Paste for Mac"
	case "windows":
		return "Cross Copy Paste for Windows"
	case "linux":
		return "Cross Copy Paste for Linux"
	case "ccopy":
		return "Cross Copy Paste for the terminal"
	}
	return "a web browser"
}
