package relay

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	mailer "crosscopypaste/server/internal/mail"
	"crosscopypaste/server/internal/passkey"
	"crosscopypaste/server/internal/passkey/passkeytest"
)

var testRP = &passkey.RP{ID: "crosscopypaste.com", Name: "Cross Copy Paste", Origins: []string{"https://crosscopypaste.com"}}

const testOrigin = "https://crosscopypaste.com"

type options struct {
	PublicKey struct {
		Challenge string `json:"challenge"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		RPID string `json:"rpId"`
		User struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"user"`
		Exclude []struct {
			ID string `json:"id"`
		} `json:"excludeCredentials"`
		Allow []struct {
			ID string `json:"id"`
		} `json:"allowCredentials"`
		Selection struct {
			ResidentKey      string `json:"residentKey"`
			UserVerification string `json:"userVerification"`
		} `json:"authenticatorSelection"`
		UserVerification string `json:"userVerification"`
	} `json:"publicKey"`
}

type passkeyReply struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Unlocks bool   `json:"unlocks"`
}

// addPasskey adds a passkey to the account the browser is signed in to; a
// non-empty wrapped means it can unlock (PRF).
func (e *cloudEnv) addPasskey(p *person, a *passkeytest.Authenticator, wrapped string) (*http.Response, string) {
	e.t.Helper()
	resp, body := e.web("POST", "/api/passkeys/start", e.proof(proofPasskey, e.browser, p.email, p.key))
	expect(e.t, resp, body, http.StatusOK)
	o := decode[options](e.t, body)
	user, err := base64.RawURLEncoding.DecodeString(o.PublicKey.User.ID)
	if err != nil || len(user) == 0 {
		e.t.Fatalf("user handle: %q", o.PublicKey.User.ID)
	}
	a.User = user
	req := map[string]any{"credential": json.RawMessage(a.Create(testRP.ID, testOrigin, o.PublicKey.Challenge))}
	if wrapped != "" {
		req["wrappedKey"] = wrapped
	}
	return e.web("POST", "/api/passkeys", req)
}

// passkeyAnswer answers a fresh passkey request (path) with a. purpose is what
// it confirms, if it does.
func (e *cloudEnv) passkeyAnswer(c *http.Client, path string, a *passkeytest.Authenticator, purpose ...string) json.RawMessage {
	e.t.Helper()
	ch := e.passkeyChallenge(c, path, purpose...)
	return a.Get(testRP.ID, testOrigin, ch)
}

func (e *cloudEnv) passkeyChallenge(c *http.Client, path string, purpose ...string) string {
	e.t.Helper()
	req := map[string]any{}
	if len(purpose) > 0 {
		req["purpose"] = purpose[0]
	}
	resp, body := e.request(c, "POST", path, req)
	expect(e.t, resp, body, http.StatusOK)
	o := decode[options](e.t, body)
	if o.PublicKey.RPID != testRP.ID || o.PublicKey.UserVerification != "required" || o.PublicKey.Challenge == "" {
		e.t.Fatalf("request options: %s", body)
	}
	return o.PublicKey.Challenge
}

func (e *cloudEnv) newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Transport: e.plain.Transport, Jar: jar}
}

func TestPasskeys(t *testing.T) {
	e := newCloudEnv(t)
	resp, body := e.request(e.plain, "GET", "/api/status", nil)
	expect(t, resp, body, http.StatusOK)
	if !strings.Contains(body, `"passkeys":true`) {
		t.Fatalf("signed out, the status doesn't say passkeys are on: %s", body)
	}
	ana := e.signUp("ana@example.com")

	resp, body = e.web("GET", "/api/passkeys", nil)
	expect(t, resp, body, http.StatusOK)
	if !strings.Contains(body, `"passkeys":[]`) {
		t.Fatalf("no passkeys yet: %s", body)
	}
	resp, body = e.web("GET", "/api/status", nil)
	expect(t, resp, body, http.StatusOK)
	if s := decode[map[string]any](t, body); s["passkeys"] != true || s["passwordChanged"] == nil {
		t.Fatalf("status: %s", body)
	}

	// Adding one that can unlock (PRF): it's named after where it's kept.
	phone := passkeytest.New(passkeytest.ES256)
	phone.AAGUID = []byte{0xea, 0x9b, 0x8d, 0x66, 0x4d, 0x01, 0x1d, 0x21, 0x3c, 0xe4, 0xb6, 0xb4, 0x8c, 0xb5, 0x75, 0xd4}
	passkeyWrapped := b64url(make([]byte, wrappedKeySize))
	resp, body = e.addPasskey(ana, phone, passkeyWrapped)
	expect(t, resp, body, http.StatusCreated)
	added := decode[struct{ Passkey passkeyReply }](t, body).Passkey
	if added.Name != "Google Password Manager" || !added.Unlocks {
		t.Fatalf("added: %s", body)
	}
	resp, body = e.addPasskey(ana, phone, passkeyWrapped) // the same one again
	expect(t, resp, body, http.StatusConflict)

	if m := e.mail.next(t); m.Kind != mailer.Passkey || m.Name != "Google Password Manager" || m.Where != "a web browser" {
		t.Fatalf("passkey email: %+v", m)
	}

	// Adding one takes a fresh proof: a session alone (a borrowed browser)
	// isn't enough, and neither is a wrong password.
	resp, body = e.web("POST", "/api/passkeys/start", map[string]any{})
	expect(t, resp, body, http.StatusBadRequest)
	wrongKey, _, _ := testKeys()
	resp, body = e.web("POST", "/api/passkeys/start", e.proof(proofPasskey, e.browser, ana.email, wrongKey))
	expect(t, resp, body, http.StatusForbidden)
	e.clk.advance(2 * time.Second) // the pause after a wrong password

	// The next one's options exclude it, and ask for a discoverable,
	// verified passkey; another passkey can stand in for the password.
	resp, body = e.web("POST", "/api/passkeys/start", map[string]any{"passkey": e.passkeyAnswer(e.browser, "/api/passkey/confirm/start", phone, proofPasskey)})
	expect(t, resp, body, http.StatusOK)
	if o := decode[options](t, body); len(o.PublicKey.Exclude) != 1 || o.PublicKey.Selection.ResidentKey != "required" ||
		o.PublicKey.Selection.UserVerification != "required" || o.PublicKey.RP.ID != testRP.ID || o.PublicKey.User.Name != ana.email {
		t.Fatalf("creation options: %s", body)
	}
	// A challenge for adding can't be used by another account, or for
	// signing in.
	ch := decode[options](t, body).PublicKey.Challenge
	resp, body = e.request(e.plain, "POST", "/api/passkey/login", map[string]any{"credential": json.RawMessage(phone.Get(testRP.ID, testOrigin, ch))})
	expect(t, resp, body, http.StatusBadRequest)

	// Signing in with it on another browser: a session, the address, the KDF
	// and both wrapped keys.
	other := e.newBrowser()
	resp, body = e.request(other, "POST", "/api/passkey/login", map[string]any{"credential": e.passkeyAnswer(other, "/api/passkey/login/start", phone)})
	expect(t, resp, body, http.StatusOK)
	got := decode[map[string]any](t, body)
	if got["email"] != ana.email || got["wrappedKey"] != ana.wrapped || got["passkeyWrappedKey"] != passkeyWrapped || got["kdf"] == nil {
		t.Fatalf("passkey sign-in: %s", body)
	}
	resp, body = e.request(other, "GET", "/api/devices", nil)
	expect(t, resp, body, http.StatusOK)

	// An app signs in as a device.
	answer := e.passkeyAnswer(e.plain, "/api/passkey/login/start", phone)
	resp, body = e.request(e.plain, "POST", "/api/passkey/login", map[string]any{"credential": answer, "device": map[string]string{"name": "Pixel"}})
	expect(t, resp, body, http.StatusCreated)
	if d := decode[map[string]any](t, body); d["token"] == nil || d["passkeyWrappedKey"] != passkeyWrapped || d["email"] != ana.email {
		t.Fatalf("device sign-in: %s", body)
	}
	// An answer works once.
	resp, body = e.request(e.plain, "POST", "/api/passkey/login", map[string]any{"credential": answer})
	expect(t, resp, body, http.StatusBadRequest)

	// The PRF output is refused, even with everything else right.
	var withPRF map[string]any
	json.Unmarshal(e.passkeyAnswer(e.plain, "/api/passkey/login/start", phone), &withPRF)
	withPRF["clientExtensionResults"] = map[string]any{"prf": map[string]any{"results": map[string]string{"first": "c2VjcmV0"}}}
	resp, body = e.request(e.plain, "POST", "/api/passkey/login", map[string]any{"credential": withPRF})
	expect(t, resp, body, http.StatusBadRequest)

	// Used from a page elsewhere.
	ch = e.passkeyChallenge(e.plain, "/api/passkey/login/start")
	resp, body = e.request(e.plain, "POST", "/api/passkey/login", map[string]any{"credential": json.RawMessage(phone.Get(testRP.ID, "https://evil.example", ch))})
	expect(t, resp, body, http.StatusUnauthorized)

	// A second passkey, without PRF: it signs in, but can't unlock.
	key := passkeytest.New(passkeytest.EdDSA)
	resp, body = e.addPasskey(ana, key, "")
	expect(t, resp, body, http.StatusCreated)
	e.mail.next(t)
	keyID := decode[struct{ Passkey passkeyReply }](t, body).Passkey
	if keyID.Unlocks || keyID.Name != "Passkey" {
		t.Fatalf("without PRF: %s", body)
	}
	resp, body = e.request(e.newBrowser(), "POST", "/api/passkey/login", map[string]any{"credential": e.passkeyAnswer(e.plain, "/api/passkey/login/start", key)})
	expect(t, resp, body, http.StatusOK)
	if got := decode[map[string]any](t, body); got["passkeyWrappedKey"] != nil || got["wrappedKey"] != ana.wrapped {
		t.Fatalf("sign-in without PRF: %s", body)
	}

	// Someone else's passkey can't confirm a change to Ana's account.
	bo := passkeytest.New(passkeytest.ES256)
	bo.User = []byte("someone else")
	ch = e.passkeyChallenge(e.browser, "/api/passkey/confirm/start", proofDelete)
	resp, body = e.web("DELETE", "/api/account", map[string]any{"passkey": json.RawMessage(bo.Get(testRP.ID, testOrigin, ch))})
	expect(t, resp, body, http.StatusUnauthorized)
	// Nor can a sign-in's challenge.
	resp, body = e.web("DELETE", "/api/account", map[string]any{"passkey": e.passkeyAnswer(e.plain, "/api/passkey/login/start", phone)})
	expect(t, resp, body, http.StatusBadRequest)

	// Nor can one that confirms something else.
	resp, body = e.web("DELETE", "/api/account", map[string]any{"passkey": e.passkeyAnswer(e.browser, "/api/passkey/confirm/start", phone, proofPassword)})
	expect(t, resp, body, http.StatusBadRequest)
	for _, purpose := range []string{"", "login", "everything"} {
		resp, body = e.web("POST", "/api/passkey/confirm/start", map[string]any{"purpose": purpose})
		expect(t, resp, body, http.StatusBadRequest)
	}

	// Changing the password with a passkey instead of the old password: the
	// passkeys stay.
	newKey, newWrapped, newKDF := testKeys()
	resp, body = e.web("POST", "/api/account/password", map[string]any{
		"passkey": e.passkeyAnswer(e.browser, "/api/passkey/confirm/start", phone, proofPassword),
		"kdf":     newKDF, "publicKey": b64url(newKey.Public().(ed25519.PublicKey)), "wrappedKey": newWrapped,
	})
	expect(t, resp, body, http.StatusNoContent)
	if m := e.mail.next(t); m.Kind != mailer.Changed {
		t.Fatalf("email: %+v", m)
	}
	resp, body = e.web("GET", "/api/passkeys", nil)
	expect(t, resp, body, http.StatusOK)
	list := decode[struct {
		Passkeys []passkeyReply
		UserID   string
	}](t, body)
	if len(list.Passkeys) != 2 || list.UserID == "" {
		t.Fatalf("after a password change: %s", body)
	}

	// Removing one: it can't sign in any more.
	resp, body = e.web("DELETE", "/api/passkeys/"+keyID.ID, nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.request(e.plain, "POST", "/api/passkey/login", map[string]any{"credential": e.passkeyAnswer(e.plain, "/api/passkey/login/start", key)})
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.web("DELETE", "/api/passkeys/"+keyID.ID, nil)
	expect(t, resp, body, http.StatusNotFound)

	// Without a session, nothing.
	resp, body = e.request(e.plain, "GET", "/api/passkeys", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.request(e.plain, "POST", "/api/passkeys/start", map[string]any{})
	expect(t, resp, body, http.StatusUnauthorized)

	// Deleting the account with a passkey.
	resp, body = e.web("DELETE", "/api/account", map[string]any{"passkey": e.passkeyAnswer(e.browser, "/api/passkey/confirm/start", phone, proofDelete)})
	expect(t, resp, body, http.StatusNoContent)
	if m := e.mail.next(t); m.Kind != mailer.Deleted {
		t.Fatalf("email: %+v", m)
	}
	resp, body = e.request(e.plain, "POST", "/api/passkey/login", map[string]any{"credential": e.passkeyAnswer(e.plain, "/api/passkey/login/start", phone)})
	expect(t, resp, body, http.StatusUnauthorized)
}

// A passkey without PRF: after the password was entered once in a browser, the
// passkey's sign-in there gets the key wrapped for that browser, and only there.
func TestPasskeyBrowsers(t *testing.T) {
	e := newCloudEnv(t)
	ana := e.signUp("ana@example.com")
	vault := passkeytest.New(passkeytest.ES256)
	resp, body := e.addPasskey(ana, vault, "")
	expect(t, resp, body, http.StatusCreated)
	e.mail.next(t)

	browser, wrapped := b64url(bytes.Repeat([]byte{7}, 16)), b64url(bytes.Repeat([]byte{9}, wrappedKeySize))
	store := map[string]string{"credentialId": b64url(vault.ID), "browser": browser, "wrappedKey": wrapped}
	login := func(browser string) map[string]any {
		t.Helper()
		req := map[string]any{"credential": e.passkeyAnswer(e.browser, "/api/passkey/login/start", vault)}
		if browser != "" {
			req["browser"] = browser
		}
		resp, body := e.web("POST", "/api/passkey/login", req)
		expect(t, resp, body, http.StatusOK)
		return decode[map[string]any](t, body)
	}
	if got := login(browser); got["browserWrappedKey"] != nil {
		t.Fatalf("before the password: %v", got)
	}
	resp, body = e.request(e.plain, "POST", "/api/passkey/browser", store)
	expect(t, resp, body, http.StatusUnauthorized)
	for _, bad := range []map[string]string{
		{"credentialId": store["credentialId"], "browser": "AAAA", "wrappedKey": wrapped},
		{"credentialId": store["credentialId"], "browser": browser, "wrappedKey": "AAAA"},
		{"browser": browser, "wrappedKey": wrapped},
	} {
		resp, body = e.web("POST", "/api/passkey/browser", bad)
		expect(t, resp, body, http.StatusBadRequest)
	}
	resp, body = e.web("POST", "/api/passkey/browser", map[string]string{"credentialId": b64url([]byte("someone else's")), "browser": browser, "wrappedKey": wrapped})
	expect(t, resp, body, http.StatusNotFound)
	resp, body = e.web("POST", "/api/passkey/browser", store)
	expect(t, resp, body, http.StatusNoContent)

	if got := login(browser); got["browserWrappedKey"] != wrapped || got["passkeyWrappedKey"] != nil {
		t.Fatalf("this browser: %v", got)
	}
	for _, other := range []string{"", b64url(bytes.Repeat([]byte{8}, 16)), "AAAA"} {
		if got := login(other); got["browserWrappedKey"] != nil {
			t.Fatalf("another browser (%q): %v", other, got)
		}
	}
}

// An app remembers the same way, with its device token: signing in with the
// passkey on that phone again gives the key back, even after signing out.
func TestPasskeyOnAPhone(t *testing.T) {
	e := newCloudEnv(t)
	ana := e.signUp("ana@example.com")
	vault := passkeytest.New(passkeytest.ES256)
	resp, body := e.addPasskey(ana, vault, "")
	expect(t, resp, body, http.StatusCreated)
	e.mail.next(t)

	phone, wrapped := b64url(bytes.Repeat([]byte{7}, 16)), b64url(bytes.Repeat([]byte{9}, wrappedKeySize))
	store := map[string]string{"credentialId": b64url(vault.ID), "browser": phone, "wrappedKey": wrapped}
	login := func() map[string]any {
		t.Helper()
		resp, body := e.request(e.plain, "POST", "/api/passkey/login", map[string]any{
			"credential": e.passkeyAnswer(e.plain, "/api/passkey/login/start", vault),
			"device":     map[string]string{"name": "Pixel"}, "browser": phone,
		})
		expect(t, resp, body, http.StatusCreated)
		return decode[map[string]any](t, body)
	}
	first := login()
	if first["browserWrappedKey"] != nil {
		t.Fatalf("before the password: %v", first)
	}
	resp, body = e.request(e.plain, "POST", "/device/passkey", store)
	expect(t, resp, body, http.StatusUnauthorized)
	// Not for another account's passkey.
	evil := unlockingPhone(t, e, e.signUp("eve@example.com"), "Evil phone")
	resp, body = e.device(evil, "POST", "/device/passkey", store)
	expect(t, resp, body, http.StatusNotFound)

	token := first["token"].(string)
	resp, body = e.device(token, "POST", "/device/passkey", store)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(token, "DELETE", "/device", nil) // signs out
	expect(t, resp, body, http.StatusNoContent)
	if again := login(); again["browserWrappedKey"] != wrapped {
		t.Fatalf("the phone asks for the password again: %v", again)
	}
}

func TestPasskeysGoWithAReset(t *testing.T) {
	e := newCloudEnv(t)
	ana := e.signUp("ana@example.com")
	resp, body := e.addPasskey(ana, passkeytest.New(passkeytest.ES256), b64url(make([]byte, wrappedKeySize)))
	expect(t, resp, body, http.StatusCreated)
	e.mail.next(t)

	resp, body = e.request(e.plain, "POST", "/api/reset", map[string]string{"email": "ana@example.com"})
	expect(t, resp, body, http.StatusAccepted)
	m := e.mail.next(t)
	key, wrapped, kdf := testKeys()
	resp, body = e.web("POST", "/api/reset/finish", map[string]any{"email": "ana@example.com", "code": m.Code, "kdf": kdf,
		"publicKey": b64url(key.Public().(ed25519.PublicKey)), "wrappedKey": wrapped})
	expect(t, resp, body, http.StatusOK)
	resp, body = e.web("GET", "/api/passkeys", nil)
	expect(t, resp, body, http.StatusOK)
	if !strings.Contains(body, `"passkeys":[]`) {
		t.Fatalf("a passkey survived a reset: %s", body)
	}
}

func TestNoPasskeysWhenSelfHosted(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	resp, body := e.request(e.plain, "POST", "/api/passkey/login/start", map[string]any{})
	expect(t, resp, body, http.StatusNotFound)
}
