package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/db"
	mailer "crosscopypaste/server/internal/mail"
)

// sentMail is a mail.Sender that keeps what it's given, for tests.
type sentMail chan mailer.Message

func (m sentMail) Send(_ context.Context, msg mailer.Message) error {
	m <- msg
	return nil
}

// next waits for the next email, other than about signing in (see signIn).
func (m sentMail) next(t *testing.T) mailer.Message {
	t.Helper()
	for {
		if msg := m.any(t); msg.Kind != mailer.SignIn {
			return msg
		}
	}
}

// signIn waits for the next email, which must be about signing in.
func (m sentMail) signIn(t *testing.T) mailer.Message {
	t.Helper()
	msg := m.any(t)
	if msg.Kind != mailer.SignIn {
		t.Fatalf("not a sign-in email: %+v", msg)
	}
	return msg
}

func (m sentMail) any(t *testing.T) mailer.Message {
	t.Helper()
	select {
	case msg := <-m:
		return msg
	case <-time.After(5 * time.Second):
		t.Fatal("no email was sent")
		return mailer.Message{}
	}
}

// none checks that no email is waiting, other than about signing in.
func (m sentMail) none(t *testing.T) {
	t.Helper()
	m.waiting(t, func(k mailer.Kind) bool { return k == mailer.SignIn })
}

// empty checks that no email at all is waiting.
func (m sentMail) empty(t *testing.T) {
	t.Helper()
	m.waiting(t, func(mailer.Kind) bool { return false })
}

func (m sentMail) waiting(t *testing.T, fine func(mailer.Kind) bool) {
	t.Helper()
	timeout := time.After(50 * time.Millisecond)
	for {
		select {
		case msg := <-m:
			if !fine(msg.Kind) {
				t.Fatalf("an email was sent: %+v", msg)
			}
		case <-timeout:
			return
		}
	}
}

type cloudEnv struct {
	*testEnv
	mail sentMail
}

// newCloudEnv starts a Cross Copy Paste Cloud server. Emails go to e.mail,
// one at a time and in order.
func newCloudEnv(t *testing.T) *cloudEnv {
	t.Helper()
	sent := make(sentMail, 100)
	return newCloudEnvSending(t, sent)
}

// newCloudEnvSending is newCloudEnv with another way to send emails.
func newCloudEnvSending(t *testing.T, sender mailer.Sender) *cloudEnv {
	t.Helper()
	sent, _ := sender.(sentMail)
	e := newTestEnv(t, 1024, nil, func(s *Server) {
		key, err := s.db.ServerKey()
		if err != nil {
			t.Fatal(err)
		}
		s.cloud, s.serverKey, s.mailer, s.mailq = true, key, sender, make(chan mailer.Message, 100)
		s.passkeys = testRP
		s.live.Store(&Live{Price: "$4.99", Contact: "support@example.com"})
		s.mailDone.Add(1)
		go s.mailWorker()
		t.Cleanup(func() { close(s.mailq) })
	})
	return &cloudEnv{testEnv: e, mail: sent}
}

// person is someone with a Cloud account, as their app sees them.
type person struct {
	email   string
	key     ed25519.PrivateKey
	wrapped string
	kdf     map[string]any
}

func testKeys() (ed25519.PrivateKey, string, map[string]any) {
	_, key, _ := ed25519.GenerateKey(nil)
	wrapped := make([]byte, wrappedKeySize)
	rand.Read(wrapped)
	salt := make([]byte, kdfSaltSize)
	rand.Read(salt)
	return key, b64url(wrapped), map[string]any{"type": "argon2id", "salt": b64url(salt), "m": kdfM, "t": kdfT, "p": kdfP}
}

func (p *person) keys() map[string]any {
	return map[string]any{"kdf": p.kdf, "publicKey": b64url(p.key.Public().(ed25519.PublicKey)), "wrappedKey": p.wrapped}
}

// signUp creates an account the way the web app does, leaving the browser
// signed in.
func (e *cloudEnv) signUp(email string) *person {
	e.t.Helper()
	resp, body := e.web("POST", "/api/signup", map[string]string{"email": email})
	expect(e.t, resp, body, http.StatusAccepted)
	m := e.mail.next(e.t)
	if m.Kind != mailer.Confirm || len(m.Code) != 6 {
		e.t.Fatalf("sign-up email: %+v", m)
	}
	p := &person{email: m.To}
	p.key, p.wrapped, p.kdf = testKeys()
	req := p.keys()
	req["email"], req["code"] = email, m.Code
	resp, body = e.web("POST", "/api/signup/finish", req)
	expect(e.t, resp, body, http.StatusOK)
	return p
}

// signedChallenge signs a fresh challenge for an address with key, to sign in.
func (e *cloudEnv) signedChallenge(c *http.Client, email string, key ed25519.PrivateKey) map[string]any {
	e.t.Helper()
	return e.proof(proofLogin, c, email, key)
}

// proof signs a fresh challenge for something else.
func (e *cloudEnv) proof(purpose string, c *http.Client, email string, key ed25519.PrivateKey) map[string]any {
	e.t.Helper()
	resp, body := e.request(c, "POST", "/api/login/start", map[string]string{"email": email})
	expect(e.t, resp, body, http.StatusOK)
	ch := decode[map[string]any](e.t, body)["challenge"].(string)
	return map[string]any{"challenge": ch, "signature": b64url(ed25519.Sign(key, proofMessage(purpose, ch)))}
}

// deviceSignIn signs an app in as a new device and returns its token.
func (e *cloudEnv) deviceSignIn(p *person, name string) (*http.Response, string) {
	e.t.Helper()
	req := e.signedChallenge(e.plain, p.email, p.key)
	req["device"] = map[string]string{"name": name}
	return e.request(e.plain, "POST", "/api/login", req)
}

func TestCloudStatusAndRoutes(t *testing.T) {
	e := newCloudEnv(t)
	if s := e.status(); s.Mode != "cloud" || !s.SetUp || s.SignedIn {
		t.Fatalf("status: %+v", s)
	}
	// What the plans give, for the apps' welcome before anyone signs in.
	resp, body := e.request(e.plain, "GET", "/api/status", nil)
	expect(t, resp, body, http.StatusOK)
	plans := decode[struct {
		Free    limits `json:"free"`
		Premium limits `json:"premium"`
	}](t, body)
	if plans.Free != (limits{ClipBytes: 16 << 10, Devices: 3}) || plans.Premium != (limits{ClipBytes: 1 << 20, Devices: 24}) {
		t.Fatalf("plans: %s", body)
	}
	for _, path := range []string{"/api/setup", "/api/secret"} {
		resp, body := e.web("POST", path, map[string]string{})
		expect(t, resp, body, http.StatusNotFound)
	}
}

func TestCloudSignUpAndSignIn(t *testing.T) {
	e := newCloudEnv(t)
	resp, body := e.web("POST", "/api/signup", map[string]string{"email": "not an address"})
	expect(t, resp, body, http.StatusBadRequest)

	// The address is tidied; a wrong code doesn't work.
	resp, body = e.web("POST", "/api/signup", map[string]string{"email": "  Ana@Example.COM "})
	expect(t, resp, body, http.StatusAccepted)
	m := e.mail.next(t)
	if m.To != "ana@example.com" || m.Kind != mailer.Confirm {
		t.Fatalf("email: %+v", m)
	}
	key, wrapped, kdf := testKeys()
	p := &person{email: m.To, key: key, wrapped: wrapped, kdf: kdf}
	req := p.keys()
	req["email"], req["code"] = "ana@example.com", "000000"
	if m.Code == "000000" {
		req["code"] = "111111"
	}
	resp, body = e.web("POST", "/api/signup/finish", req)
	expect(t, resp, body, http.StatusBadRequest)

	// Weak KDF parameters are refused.
	weak := p.keys()
	weak["kdf"] = map[string]any{"type": "argon2id", "salt": kdf["salt"], "m": 1024, "t": 1, "p": 1}
	weak["email"], weak["code"] = "ana@example.com", m.Code
	resp, body = e.web("POST", "/api/signup/finish", weak)
	expect(t, resp, body, http.StatusBadRequest)

	req["code"] = m.Code[:3] + " " + m.Code[3:] // as people type it
	resp, body = e.web("POST", "/api/signup/finish", req)
	expect(t, resp, body, http.StatusOK)
	if got := decode[map[string]string](t, body)["wrappedKey"]; got != wrapped {
		t.Fatalf("wrapped key: %q", got)
	}
	if s := e.status(); !s.SignedIn || s.Plan != "free" || s.Email != "ana@example.com" || s.Limits == nil || s.Limits.ClipBytes != 16<<10 || s.Limits.Devices != 3 ||
		s.Premium == nil || s.Premium.ClipBytes != 1<<20 || s.Premium.Devices != 24 {
		t.Fatalf("status after signing up: %+v", s)
	}

	// Signing up again with the same address: an email, but no code.
	resp, body = e.web("POST", "/api/signup", map[string]string{"email": "ana@example.com"})
	expect(t, resp, body, http.StatusTooManyRequests) // one a minute
	e.clk.advance(time.Minute)
	resp, body = e.web("POST", "/api/signup", map[string]string{"email": "ana@example.com"})
	expect(t, resp, body, http.StatusAccepted)
	if m := e.mail.next(t); m.Kind != mailer.Exists || m.Code != "" {
		t.Fatalf("second sign-up email: %+v", m)
	}

	// Signing in.
	resp, body = e.web("POST", "/api/logout", map[string]string{})
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.web("POST", "/api/login/start", map[string]string{"email": "ANA@example.com"})
	expect(t, resp, body, http.StatusOK)
	start := decode[struct {
		Challenge string          `json:"challenge"`
		KDF       json.RawMessage `json:"kdf"`
	}](t, body)
	var gotKDF map[string]any
	json.Unmarshal(start.KDF, &gotKDF)
	if gotKDF["salt"] != kdf["salt"] || gotKDF["m"] != float64(kdfM) || gotKDF["type"] != "argon2id" {
		t.Fatalf("kdf: %s", start.KDF)
	}
	resp, body = e.web("POST", "/api/login", map[string]any{"challenge": start.Challenge, "signature": b64url(ed25519.Sign(key, proofMessage(proofLogin, start.Challenge)))})
	expect(t, resp, body, http.StatusOK)
	if !e.status().SignedIn {
		t.Fatal("not signed in")
	}

	// A wrong password and an unknown address fail the same way.
	_, wrong, _ := ed25519.GenerateKey(nil)
	resp, wrongBody := e.web("POST", "/api/login", e.signedChallenge(e.browser, "ana@example.com", wrong))
	expect(t, resp, wrongBody, http.StatusUnauthorized)
	resp, unknownBody := e.web("POST", "/api/login", e.signedChallenge(e.browser, "nobody@example.com", wrong))
	expect(t, resp, unknownBody, http.StatusUnauthorized)
	if wrongBody != unknownBody || !strings.Contains(wrongBody, "wrong email or password") {
		t.Fatalf("a wrong password says %s, an unknown address %s", wrongBody, unknownBody)
	}
}

// Signing in to an address with no account answers like a real account, with
// a salt that's always the same for that address.
func TestCloudUnknownAddressLooksReal(t *testing.T) {
	e := newCloudEnv(t)
	kdf := func(email string) map[string]any {
		resp, body := e.web("POST", "/api/login/start", map[string]string{"email": email})
		expect(t, resp, body, http.StatusOK)
		var out struct {
			KDF map[string]any `json:"kdf"`
		}
		json.Unmarshal([]byte(body), &out)
		return out.KDF
	}
	a, b := kdf("nobody@example.com"), kdf("nobody@example.com")
	salt, _ := base64.RawURLEncoding.DecodeString(a["salt"].(string))
	if a["type"] != "argon2id" || len(salt) != kdfSaltSize || a["m"] != float64(kdfM) || a["salt"] != b["salt"] {
		t.Fatalf("stand-in kdf: %v, then %v", a, b)
	}
	if c := kdf("someone-else@example.com"); c["salt"] == a["salt"] {
		t.Fatal("two addresses got the same stand-in salt")
	}
}

func TestCloudDevicesAndPlans(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")

	resp, body := e.deviceSignIn(p, "  Phone ")
	expect(t, resp, body, http.StatusCreated)
	got := decode[map[string]string](t, body)
	token := got["token"]
	if got["name"] != "Phone" || len(token) != 43 || got["wrappedKey"] != p.wrapped {
		t.Fatalf("device sign-in: %v", got)
	}
	resp, body = e.device(token, "GET", "/device", nil)
	expect(t, resp, body, http.StatusOK)
	if me := decode[deviceSelf](t, body); me.Plan != "free" || me.Limits.ClipBytes != 16<<10 || me.Limits.Devices != 3 || me.Via != "" ||
		me.Email != "ana@example.com" || me.Premium == nil || *me.Premium != (limits{ClipBytes: 1 << 20, Devices: 24}) || me.Count != 1 {
		t.Fatalf("/device: %+v", me)
	}

	// The free plan's clip size.
	big := clipBody(string(bytes.Repeat([]byte{'x'}, 16<<10+headerSize+tagSize+1)), 1)
	resp, body = e.device(token, "PUT", "/clip", big)
	expect(t, resp, body, http.StatusRequestEntityTooLarge)
	if got := decode[map[string]any](t, body); got["limit"] != float64(16<<10) {
		t.Fatalf("413: %s", body)
	}
	resp, body = e.device(token, "PUT", "/clip", clipBody(string(bytes.Repeat([]byte{'x'}, 16<<10+headerSize+tagSize)), 1))
	expect(t, resp, body, http.StatusNoContent)

	// The free plan's devices: the browser isn't one.
	tokens := map[string]string{}
	for _, name := range []string{"Laptop", "Tablet"} {
		resp, body = e.deviceSignIn(p, name)
		expect(t, resp, body, http.StatusCreated)
		tokens[name] = decode[map[string]string](t, body)["token"]
	}
	resp, body = e.deviceSignIn(p, "One too many")
	expect(t, resp, body, http.StatusForbidden)
	full := decode[struct {
		Error   string       `json:"error"`
		Plan    string       `json:"plan"`
		Limit   int          `json:"limit"`
		Devices []deviceJSON `json:"devices"`
	}](t, body)
	var names []string
	for _, d := range full.Devices {
		names = append(names, d.Name)
	}
	slices.Sort(names)
	if full.Limit != 3 || full.Plan != "free" || !strings.Contains(full.Error, "upgrade to Premium") || !slices.Equal(names, []string{"Laptop", "Phone", "Tablet"}) {
		t.Fatalf("403: %s", body)
	}
	resp, body = e.web("POST", "/api/devices", map[string]string{"name": "Also too many", "wrappedKey": testSetupKey})
	expect(t, resp, body, http.StatusForbidden)
	if strings.Contains(body, `"devices"`) {
		t.Fatalf("403 for the web lists devices: %s", body)
	}
	// Signing out frees a place; with the wrong password, the list stays hidden.
	resp, body = e.device(tokens["Tablet"], "DELETE", "/device", nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.deviceSignIn(p, "Tablet again")
	expect(t, resp, body, http.StatusCreated)
	_, wrongKey, _ := ed25519.GenerateKey(nil)
	wrong := e.signedChallenge(e.plain, p.email, wrongKey)
	wrong["device"] = map[string]string{"name": "Guess"}
	resp, body = e.request(e.plain, "POST", "/api/login", wrong)
	expect(t, resp, body, http.StatusUnauthorized)
	e.clk.advance(loginRetryDelay)

	// Premium; and changing a plan applies at once.
	acct, _ := e.db.AccountByEmail("ana@example.com")
	if err := e.db.SetAccountPlan(acct.ID, db.PlanPremium); err != nil {
		t.Fatal(err)
	}
	if s := e.status(); s.Plan != "premium" || s.Limits.ClipBytes != 1<<20 || s.Limits.Devices != 24 {
		t.Fatalf("premium: %+v", s)
	}
	resp, body = e.device(token, "PUT", "/clip", big)
	expect(t, resp, body, http.StatusNoContent)
	e.db.SetPlan(db.Plan{Name: db.PlanPremium, ClipBytes: 2 << 20, Devices: 4})
	resp, body = e.deviceSignIn(p, "Fourth")
	expect(t, resp, body, http.StatusCreated)
	resp, body = e.deviceSignIn(p, "Fifth")
	expect(t, resp, body, http.StatusForbidden)
	if !strings.Contains(body, "Premium allows 4 devices") {
		t.Fatalf("403: %s", body)
	}
}

func TestCloudReset(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	resp, body := e.deviceSignIn(p, "Phone")
	expect(t, resp, body, http.StatusCreated)
	token := decode[map[string]string](t, body)["token"]
	e.device(token, "PUT", "/clip", clipBody("sealed-with-the-old-content-key", 3))

	// No account: no email (but the same answer).
	resp, body = e.web("POST", "/api/reset", map[string]string{"email": "nobody@example.com"})
	expect(t, resp, body, http.StatusAccepted)
	e.mail.none(t)

	resp, body = e.web("POST", "/api/reset", map[string]string{"email": "ana@example.com"})
	expect(t, resp, body, http.StatusAccepted)
	m := e.mail.next(t)
	if m.Kind != mailer.Reset || len(m.Code) != 6 {
		t.Fatalf("reset email: %+v", m)
	}
	key, wrapped, kdf := testKeys()
	fresh := &person{email: p.email, key: key, wrapped: wrapped, kdf: kdf}
	req := fresh.keys()
	req["email"], req["code"] = p.email, m.Code

	other, _ := cookiejar.New(nil)
	newBrowser := &http.Client{Transport: e.plain.Transport, Jar: other}
	resp, body = e.request(newBrowser, "POST", "/api/reset/finish", req)
	expect(t, resp, body, http.StatusOK)
	if changed := e.mail.next(t); changed.Kind != mailer.Changed || !changed.WasReset || changed.Where != "a web browser" {
		t.Fatalf("after the reset: %+v", changed)
	}
	resp, body = e.request(newBrowser, "POST", "/api/reset/finish", req)
	expect(t, resp, body, http.StatusBadRequest) // the code works once

	// A new content key: the devices, sessions and the waiting clip are gone.
	resp, body = e.device(token, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	if e.status().SignedIn {
		t.Fatal("an old session survived the reset")
	}
	resp, body = e.request(newBrowser, "GET", "/api/clip", nil)
	expect(t, resp, body, http.StatusOK)
	if strings.TrimSpace(body) != `{"clip":null}` {
		t.Fatalf("the old clip survived: %s", body)
	}
	resp, body = e.web("POST", "/api/login", e.signedChallenge(e.browser, p.email, p.key))
	expect(t, resp, body, http.StatusUnauthorized)
	e.clk.advance(loginRetryDelay)
	resp, body = e.web("POST", "/api/login", e.signedChallenge(e.browser, p.email, key))
	expect(t, resp, body, http.StatusOK)
}

func TestCloudChangePassword(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	resp, body := e.deviceSignIn(p, "Phone")
	expect(t, resp, body, http.StatusCreated)
	token := decode[map[string]string](t, body)["token"]

	key, wrapped, kdf := testKeys()
	fresh := &person{email: p.email, key: key, wrapped: wrapped, kdf: kdf}

	// A session isn't enough: it takes the current password.
	req := e.proof(proofPassword, e.browser, p.email, key)
	for k, v := range fresh.keys() {
		req[k] = v
	}
	resp, body = e.web("POST", "/api/account/password", req, "X-Ccopy-App", "windows/0.3.0")
	expect(t, resp, body, http.StatusForbidden) // not 401: the session is still good
	if !e.status().SignedIn {
		t.Fatal("a wrong current password signed the browser out")
	}
	e.clk.advance(loginRetryDelay)

	// Nor does a signature for signing in.
	req = e.signedChallenge(e.browser, p.email, p.key)
	for k, v := range fresh.keys() {
		req[k] = v
	}
	resp, body = e.web("POST", "/api/account/password", req)
	expect(t, resp, body, http.StatusForbidden)
	e.clk.advance(loginRetryDelay)

	req = e.proof(proofPassword, e.browser, p.email, p.key)
	for k, v := range fresh.keys() {
		req[k] = v
	}
	resp, body = e.web("POST", "/api/account/password", req, "X-Ccopy-App", "windows/0.3.0")
	expect(t, resp, body, http.StatusNoContent)
	if m := e.mail.next(t); m.Kind != mailer.Changed || m.WasReset || m.Where != "Cross Copy Paste for Windows" || m.To != "ana@example.com" {
		t.Fatalf("email: %+v", m)
	}

	// Devices and this session carry on; the new password signs in.
	resp, body = e.device(token, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusNoContent)
	if !e.status().SignedIn {
		t.Fatal("changing the password signed the browser out")
	}
	resp, body = e.web("POST", "/api/login", e.signedChallenge(e.browser, p.email, key))
	expect(t, resp, body, http.StatusOK)
	if got := decode[map[string]string](t, body)["wrappedKey"]; got != wrapped {
		t.Fatalf("wrapped key after the change: %q", got)
	}
}

func TestCloudDeleteAccount(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	resp, body := e.deviceSignIn(p, "Phone")
	expect(t, resp, body, http.StatusCreated)
	token := decode[map[string]string](t, body)["token"]

	resp, body = e.web("DELETE", "/api/account", e.proof(proofDelete, e.browser, p.email, p.key))
	expect(t, resp, body, http.StatusNoContent)
	if m := e.mail.next(t); m.Kind != mailer.Deleted || m.To != "ana@example.com" {
		t.Fatalf("email: %+v", m)
	}
	resp, body = e.device(token, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	if e.status().SignedIn {
		t.Fatal("still signed in")
	}
	resp, body = e.web("POST", "/api/login", e.signedChallenge(e.browser, p.email, p.key))
	expect(t, resp, body, http.StatusUnauthorized)

	// The address is free again.
	e.clk.advance(time.Minute)
	e.signUp("ana@example.com")
}

// TestCloudDeviceDeletesAccount: the apps delete the account with the
// device's token and a fresh signature, since they have no session.
func TestCloudDeviceDeletesAccount(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	resp, body := e.deviceSignIn(p, "Phone")
	expect(t, resp, body, http.StatusCreated)
	token := decode[map[string]string](t, body)["token"]

	_, wrongKey, _ := ed25519.GenerateKey(nil)
	resp, body = e.device(token, "DELETE", "/device/account", e.proof(proofDelete, e.plain, p.email, wrongKey))
	expect(t, resp, body, http.StatusForbidden)
	if !strings.Contains(body, "wrong password") {
		t.Fatalf("403: %s", body)
	}
	resp, body = e.device(token, "GET", "/device", nil)
	expect(t, resp, body, http.StatusOK)
	e.mail.none(t)
	e.clk.advance(loginRetryDelay)

	resp, body = e.device(token, "DELETE", "/device/account", e.proof(proofDelete, e.plain, p.email, p.key))
	expect(t, resp, body, http.StatusNoContent)
	if m := e.mail.next(t); m.Kind != mailer.Deleted || m.To != "ana@example.com" {
		t.Fatalf("email: %+v", m)
	}
	resp, body = e.device(token, "GET", "/device", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	if e.status().SignedIn {
		t.Fatal("the browser is still signed in")
	}
}

func TestCloudAccountsStayApart(t *testing.T) {
	e := newCloudEnv(t)
	ana := e.signUp("ana@example.com")
	resp, body := e.deviceSignIn(ana, "Ana's phone")
	expect(t, resp, body, http.StatusCreated)
	anaToken := decode[map[string]string](t, body)["token"]

	other, _ := cookiejar.New(nil)
	e.browser = &http.Client{Transport: e.plain.Transport, Jar: other}
	ben := e.signUp("ben@example.com")
	resp, body = e.deviceSignIn(ben, "Ben's phone")
	expect(t, resp, body, http.StatusCreated)
	benToken := decode[map[string]string](t, body)["token"]

	e.device(anaToken, "PUT", "/clip", clipBody("for-ana's-devices-only", 3))
	resp, body = e.device(benToken, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.web("GET", "/api/devices", nil) // Ben's browser
	expect(t, resp, body, http.StatusOK)
	if strings.Contains(body, "Ana") {
		t.Fatalf("Ben sees Ana's devices: %s", body)
	}
}

func TestCleanEmail(t *testing.T) {
	for in, want := range map[string]string{" Ana@Example.COM ": "ana@example.com", "a.b+c@x.co.uk": "a.b+c@x.co.uk"} {
		if got, err := cleanEmail(in); err != nil || got != want {
			t.Errorf("cleanEmail(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "ana", "ana@", "@example.com", "Ana <ana@example.com>", "ana@localhost", "a b@example.com", strings.Repeat("a", 250) + "@example.com"} {
		if _, err := cleanEmail(in); err == nil {
			t.Errorf("cleanEmail(%q) took it", in)
		}
	}
}

func TestParseKDF(t *testing.T) {
	salt := b64url(make([]byte, kdfSaltSize))
	good := `{"type":"argon2id","salt":"` + salt + `","m":65536,"t":3,"p":4,"extra":1}`
	got, err := parseKDF(json.RawMessage(good))
	if err != nil || got != `{"type":"argon2id","salt":"`+salt+`","m":65536,"t":3,"p":4}` {
		t.Fatalf("parseKDF: %s %v", got, err)
	}
	for _, bad := range []string{`{}`, `{"type":"secret"}`, `"x"`,
		`{"type":"argon2id","salt":"AAAA","m":65536,"t":3,"p":4}`,
		`{"type":"argon2id","salt":"` + salt + `","m":65535,"t":3,"p":4}`,
		`{"type":"argon2id","salt":"` + salt + `","m":65536,"t":11,"p":4}`,
		`{"type":"argon2id","salt":"` + salt + `","m":65536,"t":3,"p":17}`,
		`{"type":"argon2id","salt":"` + salt + `","m":2000000,"t":3,"p":4}`} {
		if _, err := parseKDF(json.RawMessage(bad)); err == nil {
			t.Errorf("parseKDF took %s", bad)
		}
	}
}

func TestLimiter(t *testing.T) {
	clk := newClock()
	l := newLimiter(clk.now)
	for range 3 {
		if !l.allow("k", 3, time.Minute) {
			t.Fatal("refused within the limit")
		}
	}
	if l.allow("k", 3, time.Minute) {
		t.Fatal("allowed over the limit")
	}
	if !l.allow("other", 3, time.Minute) {
		t.Fatal("another key was held up")
	}
	clk.advance(time.Minute)
	if !l.allow("k", 3, time.Minute) {
		t.Fatal("still refused after the window")
	}
}

// Every sign-in is emailed: in an app or a browser, and a device added with a
// setup code (once, however often it claims). Not a wrong password.
func TestCloudSignInEmails(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	e.mail.empty(t) // creating the account isn't signing in

	signIn := func(want mailer.Message, req map[string]any, status int, headers ...string) string {
		t.Helper()
		resp, body := e.request(e.newBrowser(), "POST", "/api/login", req, headers...)
		expect(t, resp, body, status)
		m := e.mail.signIn(t)
		want.To, want.Kind, want.When = p.email, mailer.SignIn, m.When
		if m != want || m.When.IsZero() {
			t.Fatalf("got %+v, want %+v", m, want)
		}
		return body
	}
	chrome := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36"
	signIn(mailer.Message{Name: "Chrome on Windows", Where: "a web browser", How: "Password"},
		e.signedChallenge(e.plain, p.email, p.key), http.StatusOK, "User-Agent", chrome)
	app := e.signedChallenge(e.plain, p.email, p.key)
	app["device"] = map[string]string{"name": "Pixel 9"}
	signIn(mailer.Message{Name: "Pixel 9", Where: "Cross Copy Paste for Android", How: "Password"},
		app, http.StatusCreated, "X-Ccopy-App", "android/0.3.0")

	wrong, _, _ := testKeys()
	resp, body := e.request(e.plain, "POST", "/api/login", e.signedChallenge(e.plain, p.email, wrong))
	expect(t, resp, body, http.StatusUnauthorized)
	e.mail.empty(t)

	_, setup := e.addDeviceCode("Work laptop")
	e.mail.empty(t)
	// A claim may say JSON and have nothing in it.
	resp, body = e.device(setup, "POST", "/device/claim", "", "Content-Type", "application/json", "X-Ccopy-App", "windows/0.3.0")
	expect(t, resp, body, http.StatusOK)
	for range 2 {
		resp, body = e.device(setup, "POST", "/device/claim", map[string]string{}, "X-Ccopy-App", "windows/0.3.0")
		expect(t, resp, body, http.StatusOK)
	}
	if m := e.mail.signIn(t); m.Name != "Work laptop" || m.Where != "Cross Copy Paste for Windows" || m.How != "Setup code" {
		t.Fatalf("setup code: %+v", m)
	}
	e.mail.empty(t)
}

// A phone whose app was installed again signs in to its old place.
func TestCloudTheSamePhoneAgain(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	which := b64url(bytes.Repeat([]byte{7}, installSize))
	signIn := func(install string) map[string]string {
		t.Helper()
		req := e.signedChallenge(e.plain, p.email, p.key)
		req["device"] = map[string]string{"name": "Pixel 9", "install": install}
		resp, body := e.request(e.plain, "POST", "/api/login", req)
		expect(t, resp, body, http.StatusCreated)
		return decode[map[string]string](t, body)
	}
	first, again := signIn(which), signIn(which)
	if first["id"] != again["id"] || first["token"] == again["token"] {
		t.Fatalf("again: %v, then %v", first, again)
	}
	resp, body := e.device(first["token"], "GET", "/device", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.device(again["token"], "GET", "/device", nil)
	expect(t, resp, body, http.StatusOK)
	// One that doesn't say, or says it wrongly, is a new device.
	if signIn("")["id"] == first["id"] || signIn(b64url([]byte("short")))["id"] == first["id"] {
		t.Fatal("took another phone's place")
	}
}
