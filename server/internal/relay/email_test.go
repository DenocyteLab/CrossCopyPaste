package relay

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/db"
	mailer "crosscopypaste/server/internal/mail"
)

// changeEmail asks to move the signed-in account to a new address, with a
// fresh proof of the password.
func (e *cloudEnv) changeEmail(p *person, email string) (*http.Response, string) {
	e.t.Helper()
	req := e.proof(proofEmail, e.browser, p.email, p.key)
	req["email"] = email
	return e.web("POST", "/api/account/email", req)
}

func TestCloudChangeEmail(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	resp, body := e.deviceSignIn(p, "Phone")
	expect(t, resp, body, http.StatusCreated)
	token := decode[map[string]string](t, body)["token"]
	e.mail.signIn(t)

	resp, body = e.changeEmail(p, " Ana.New@Example.com ")
	expect(t, resp, body, http.StatusAccepted)
	m := e.mail.next(t)
	if m.Kind != mailer.ConfirmEmail || m.To != "ana.new@example.com" || m.Address != "ana@example.com" || m.Token == "" {
		t.Fatalf("email: %+v", m)
	}
	resp, body = e.web("GET", "/api/status", nil)
	if st := decode[map[string]any](t, body); st["emailChange"].(map[string]any)["email"] != "ana.new@example.com" || st["email"] != "ana@example.com" {
		t.Fatalf("status while waiting: %s", body)
	}

	// The link works anywhere, without signing in.
	resp, body = e.request(e.plain, "POST", "/api/email/confirm", map[string]string{"token": m.Token})
	expect(t, resp, body, http.StatusOK)
	if decode[map[string]string](t, body)["email"] != "ana.new@example.com" {
		t.Fatalf("confirm: %s", body)
	}
	if m := e.mail.next(t); m.Kind != mailer.EmailChanged || m.To != "ana@example.com" || m.Address != "ana.new@example.com" || m.Contact != "support@example.com" {
		t.Fatalf("email to the old address: %+v", m)
	}
	// Once.
	resp, body = e.request(e.plain, "POST", "/api/email/confirm", map[string]string{"token": m.Token})
	expect(t, resp, body, http.StatusNotFound)

	// The browser and the device carry on; signing in takes the new address.
	resp, body = e.web("GET", "/api/status", nil)
	st := decode[map[string]any](t, body)
	if st["email"] != "ana.new@example.com" || st["emailChange"] != nil || st["emailChangeAfter"] == nil {
		t.Fatalf("status after: %s", body)
	}
	resp, body = e.device(token, "GET", "/device", nil)
	expect(t, resp, body, http.StatusOK)
	resp, body = e.request(e.plain, "POST", "/api/login", e.signedChallenge(e.plain, "ana.new@example.com", p.key))
	expect(t, resp, body, http.StatusOK)

	// Once a month at most.
	p.email = "ana.new@example.com"
	resp, body = e.changeEmail(p, "ana.third@example.com")
	expect(t, resp, body, http.StatusConflict)
	if !strings.Contains(body, "once a month") || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("%s", body)
	}
	e.clk.advance(db.EmailChangeEvery)
	resp, body = e.web("POST", "/api/login", e.signedChallenge(e.browser, p.email, p.key)) // a month on: signed out by then
	expect(t, resp, body, http.StatusOK)
	resp, body = e.changeEmail(p, "ana.third@example.com")
	expect(t, resp, body, http.StatusAccepted)
}

func TestCloudChangeEmailRefused(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	e.clk.advance(time.Minute)
	e.signUp("ben@example.com") // signs this browser in as Ben...
	e.web("POST", "/api/logout", nil)
	resp, body := e.web("POST", "/api/login", e.signedChallenge(e.browser, p.email, p.key)) // ...and back as Ana
	expect(t, resp, body, http.StatusOK)
	e.mail.signIn(t)

	// A wrong password, or the address it has.
	other, _, _ := testKeys()
	req := e.proof(proofEmail, e.browser, p.email, other)
	req["email"] = "ana.new@example.com"
	resp, body = e.web("POST", "/api/account/email", req)
	expect(t, resp, body, http.StatusForbidden)
	e.clk.advance(loginRetryDelay)
	resp, body = e.changeEmail(p, "ana@example.com")
	expect(t, resp, body, http.StatusBadRequest)

	// An address with an account gets the link like any other: only its page says no.
	resp, body = e.changeEmail(p, "ben@example.com")
	expect(t, resp, body, http.StatusAccepted)
	m := e.mail.next(t)
	resp, body = e.request(e.plain, "POST", "/api/email/confirm", map[string]string{"token": m.Token})
	expect(t, resp, body, http.StatusConflict)
	if a, _ := e.db.AccountByEmail("ana@example.com"); a.ID == "" {
		t.Fatal("the address changed anyway")
	}

	// Sent again: a new link, and the old one stops working. Cancelled: neither works.
	e.clk.advance(time.Minute)
	resp, body = e.changeEmail(p, "ana.new@example.com")
	expect(t, resp, body, http.StatusAccepted)
	first := e.mail.next(t)
	e.clk.advance(time.Minute)
	resp, body = e.web("POST", "/api/account/email/again", map[string]string{})
	expect(t, resp, body, http.StatusAccepted)
	second := e.mail.next(t)
	if second.Token == first.Token || second.To != "ana.new@example.com" {
		t.Fatalf("sent again: %+v", second)
	}
	resp, body = e.request(e.plain, "POST", "/api/email/confirm", map[string]string{"token": first.Token})
	expect(t, resp, body, http.StatusNotFound)
	resp, body = e.web("DELETE", "/api/account/email", nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.request(e.plain, "POST", "/api/email/confirm", map[string]string{"token": second.Token})
	expect(t, resp, body, http.StatusNotFound)
	resp, body = e.web("POST", "/api/account/email/again", map[string]string{})
	expect(t, resp, body, http.StatusNotFound)
	e.mail.none(t)
}
