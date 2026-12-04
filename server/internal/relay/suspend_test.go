package relay

import (
	"net/http"
	"strings"
	"testing"
	"time"

	mailer "crosscopypaste/server/internal/mail"
)

// expectSuspended checks for the 403 that says the account is suspended.
func expectSuspended(t *testing.T, resp *http.Response, body string) {
	t.Helper()
	expect(t, resp, body, http.StatusForbidden)
	out := decode[map[string]any](t, body)
	if out["suspended"] != true || !strings.Contains(out["error"].(string), "support@example.com") {
		t.Fatalf("not the suspended answer: %s", body)
	}
}

func TestCloudSuspendedAccount(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	resp, body := e.deviceSignIn(p, "Phone")
	expect(t, resp, body, http.StatusCreated)
	token := decode[map[string]string](t, body)["token"]
	_, setup := e.addDeviceCode("Laptop")
	acct, _ := e.db.AccountByEmail("ana@example.com")
	if err := e.db.SuspendAccount(acct.ID); err != nil {
		t.Fatal(err)
	}

	// Its devices get 403, not 401, so the apps keep their sign-in.
	resp, body = e.device(token, "GET", "/device", nil)
	expectSuspended(t, resp, body)
	resp, body = e.device(token, "GET", "/clip", nil)
	expectSuspended(t, resp, body)
	// Setup codes made before don't work.
	resp, body = e.device(setup, "POST", "/device/claim", nil)
	expectSuspended(t, resp, body)
	// The browser that's signed in can't do anything but see that.
	resp, body = e.web("GET", "/api/devices", nil)
	expectSuspended(t, resp, body)
	resp, body = e.web("POST", "/api/devices", map[string]string{"name": "Tablet", "wrappedKey": testSetupKey})
	expectSuspended(t, resp, body)
	resp, body = e.web("GET", "/api/status", nil)
	expect(t, resp, body, http.StatusOK)
	if st := decode[map[string]any](t, body); st["suspended"] != true || st["contact"] != "support@example.com" || st["signedIn"] != true {
		t.Fatalf("status: %s", body)
	}

	// Signing in: an app can't, and isn't added as a device.
	resp, body = e.deviceSignIn(p, "Tablet")
	expectSuspended(t, resp, body)
	if list, _ := e.db.Devices(acct.ID); len(list) != 2 {
		t.Fatalf("devices: %+v", list)
	}
	// A browser can, but only to see that it's suspended.
	resp, body = e.web("POST", "/api/login", e.signedChallenge(e.browser, p.email, p.key))
	expect(t, resp, body, http.StatusOK)
	if out := decode[map[string]any](t, body); out["suspended"] != true {
		t.Fatalf("sign-in: %s", body)
	}
	e.mail.signIn(t)

	// A wrong password says nothing about it.
	other, _, _ := testKeys()
	resp, body = e.request(e.plain, "POST", "/api/login", e.signedChallenge(e.plain, p.email, other))
	expect(t, resp, body, http.StatusUnauthorized)
	if strings.Contains(body, "suspended") {
		t.Fatalf("a wrong password learned it's suspended: %s", body)
	}
	e.clk.advance(loginRetryDelay)

	// Resetting the password doesn't get round it.
	resp, body = e.request(e.plain, "POST", "/api/reset", map[string]string{"email": p.email})
	expect(t, resp, body, http.StatusAccepted)
	m := e.mail.next(t)
	_, newWrapped, newKDF := testKeys()
	np := &person{email: p.email, key: other, wrapped: newWrapped, kdf: newKDF}
	req := np.keys()
	req["email"], req["code"] = p.email, m.Code
	resp, body = e.request(e.plain, "POST", "/api/reset/finish", req)
	expectSuspended(t, resp, body)
	if a, _ := e.db.Account(acct.ID); string(a.LoginKey) != string(acct.LoginKey) {
		t.Fatal("the reset changed the keys")
	}

	// Unsuspended, everything works again.
	if err := e.db.UnsuspendAccount(acct.ID); err != nil {
		t.Fatal(err)
	}
	resp, body = e.device(token, "GET", "/device", nil)
	expect(t, resp, body, http.StatusOK)
	resp, body = e.web("GET", "/api/devices", nil)
	expect(t, resp, body, http.StatusOK)
	e.mail.none(t)
}

// A suspended account's owner may still delete it, and then its address
// can't sign up again.
func TestCloudDeletingASuspendedAccount(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	acct, _ := e.db.AccountByEmail("ana@example.com")
	if err := e.db.SuspendAccount(acct.ID); err != nil {
		t.Fatal(err)
	}
	resp, body := e.web("DELETE", "/api/account", e.proof(proofDelete, e.browser, p.email, p.key))
	expect(t, resp, body, http.StatusNoContent)
	if m := e.mail.next(t); m.Kind != mailer.Deleted || !m.Barred || m.Contact != "support@example.com" {
		t.Fatalf("email: %+v", m)
	}

	e.clk.advance(time.Minute)
	resp, body = e.web("POST", "/api/signup", map[string]string{"email": "ana@example.com"})
	expect(t, resp, body, http.StatusAccepted)
	if m := e.mail.next(t); m.Kind != mailer.Barred || m.To != "ana@example.com" || m.Code != "" || m.Contact != "support@example.com" {
		t.Fatalf("email: %+v", m)
	}
}

func TestCloudBarredAddress(t *testing.T) {
	e := newCloudEnv(t)
	if err := e.db.Bar("ana@example.com"); err != nil {
		t.Fatal(err)
	}
	// It answers as usual: only the address learns, by email.
	resp, body := e.request(e.plain, "POST", "/api/signup", map[string]string{"email": " Ana@Example.com "})
	expect(t, resp, body, http.StatusAccepted)
	if m := e.mail.next(t); m.Kind != mailer.Barred || m.To != "ana@example.com" {
		t.Fatalf("email: %+v", m)
	}
	p := &person{email: "ana@example.com"}
	p.key, p.wrapped, p.kdf = testKeys()
	req := p.keys()
	req["email"], req["code"] = p.email, "123456"
	resp, body = e.request(e.plain, "POST", "/api/signup/finish", req)
	expect(t, resp, body, http.StatusBadRequest)

	// Barred after the code was sent: the code doesn't work.
	e.clk.advance(time.Minute)
	resp, body = e.request(e.plain, "POST", "/api/signup", map[string]string{"email": "ben@example.com"})
	expect(t, resp, body, http.StatusAccepted)
	m := e.mail.next(t)
	if err := e.db.Bar("ben@example.com"); err != nil {
		t.Fatal(err)
	}
	req = p.keys()
	req["email"], req["code"] = "ben@example.com", m.Code
	resp, body = e.request(e.plain, "POST", "/api/signup/finish", req)
	expect(t, resp, body, http.StatusBadRequest)

	// Unbarred, it signs up as usual.
	if err := e.db.Unbar("ana@example.com"); err != nil {
		t.Fatal(err)
	}
	e.signUp("ana@example.com")
}
