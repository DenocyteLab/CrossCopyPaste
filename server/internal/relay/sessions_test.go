package relay

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"crosscopypaste/server/internal/db"
)

type browserList struct {
	Browsers []browserJSON `json:"browsers"`
}

// The browsers signed in are listed, and one signed out from the list stays
// out, even if it stays signed in by itself.
func TestBrowsers(t *testing.T) {
	e := newCloudEnv(t)
	ana := e.signUp("ana@example.com")
	signIn := func(c *http.Client, again bool) (*http.Response, string) {
		t.Helper()
		req := e.signedChallenge(c, ana.email, ana.key)
		if again {
			req["again"] = true
		}
		return e.request(c, "POST", "/api/login", req)
	}
	list := func() []browserJSON {
		t.Helper()
		resp, body := e.web("GET", "/api/browsers", nil)
		expect(t, resp, body, http.StatusOK)
		return decode[browserList](t, body).Browsers
	}
	got := list()
	if len(got) != 1 || !got[0].Current || got[0].Browser != "A browser" || got[0].ID == "" || got[0].SignedIn.IsZero() || got[0].LastSeen.IsZero() ||
		got[0].Host != "" { // always the same on the Cloud
		t.Fatalf("one browser: %+v", got)
	}

	// Another browser, twice: one line.
	phone := e.newBrowser()
	for range 2 {
		resp, body := signIn(phone, false)
		expect(t, resp, body, http.StatusOK)
	}
	got = list()
	if len(got) != 2 || !got[0].Current || got[1].Current {
		t.Fatalf("two browsers: %+v", got)
	}

	// Signing in again by itself: only when its session may be continued. It's
	// still the same line, and no email says so.
	resp, body := e.request(phone, "POST", "/api/browsers/keep", map[string]any{})
	expect(t, resp, body, http.StatusNoContent)
	for range 2 {
		e.mail.signIn(t)
	}
	since := got[1]
	e.clk.advance(db.SessionMax + time.Hour)
	resp, body = e.request(phone, "GET", "/api/browsers", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = signIn(phone, true)
	expect(t, resp, body, http.StatusOK)
	if decode[map[string]string](t, body)["wrappedKey"] != ana.wrapped {
		t.Fatalf("continuing gave %s", body)
	}
	e.mail.empty(t)
	resp, body = signIn(e.browser, true) // didn't stay signed in, and its session is over
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = signIn(e.newBrowser(), true) // was never signed in
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = signIn(e.browser, false)
	expect(t, resp, body, http.StatusOK)
	got = list()
	if len(got) != 2 || got[1].ID != since.ID || !got[1].SignedIn.Equal(since.SignedIn) || !got[1].LastSeen.After(since.LastSeen) {
		t.Fatalf("continued: %+v, was %+v", got, since)
	}

	// Signed out from the list: for good.
	resp, body = e.web("DELETE", "/api/browsers/"+got[1].ID, nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.request(phone, "GET", "/api/browsers", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = signIn(phone, true)
	expect(t, resp, body, http.StatusUnauthorized)
	if got = list(); len(got) != 1 || !got[0].Current {
		t.Fatalf("after signing the other out: %+v", got)
	}

	// All the others; not this one, and nobody else's.
	others := []*http.Client{phone, e.newBrowser(), e.newBrowser()}
	for _, c := range others {
		resp, body = signIn(c, false)
		expect(t, resp, body, http.StatusOK)
	}
	if got = list(); len(got) != 4 {
		t.Fatalf("four browsers: %+v", got)
	}
	mine := e.browser
	e.browser = e.newBrowser()
	e.signUp("eve@example.com")
	resp, body = e.web("DELETE", "/api/browsers/"+got[1].ID, nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.web("DELETE", "/api/browsers", nil)
	expect(t, resp, body, http.StatusNoContent)
	e.browser = mine
	if got = list(); len(got) != 4 {
		t.Fatalf("somebody else signed them out: %+v", got)
	}
	resp, body = e.web("DELETE", "/api/browsers", nil)
	expect(t, resp, body, http.StatusNoContent)
	if got = list(); len(got) != 1 || !got[0].Current {
		t.Fatalf("after signing the others out: %+v", got)
	}
	for _, c := range others {
		resp, body = e.request(c, "GET", "/api/devices", nil)
		expect(t, resp, body, http.StatusUnauthorized)
	}

	// Signing out ends it, with its cookies.
	resp, body = e.web("POST", "/api/logout", map[string]any{})
	expect(t, resp, body, http.StatusNoContent)
	gone := map[string]bool{}
	for _, c := range resp.Cookies() {
		gone[c.Name] = c.MaxAge < 0 && c.HttpOnly && c.Secure && c.SameSite == http.SameSiteStrictMode
	}
	if !maps.Equal(gone, map[string]bool{sessionCookie: true, browserCookie: true}) {
		t.Fatalf("cookies after signing out: %v", resp.Cookies())
	}
	resp, body = signIn(e.browser, true)
	expect(t, resp, body, http.StatusUnauthorized)
}

// A browser that isn't used for long has to sign in, though it stayed signed in.
func TestBrowsersDontStayForever(t *testing.T) {
	e := newCloudEnv(t)
	ana := e.signUp("ana@example.com")
	resp, body := e.web("POST", "/api/browsers/keep", map[string]any{})
	expect(t, resp, body, http.StatusNoContent)
	e.clk.advance(db.SessionKept - time.Hour)
	if err := e.db.PruneSessions(); err != nil {
		t.Fatal(err)
	}
	again := func() map[string]any {
		req := e.signedChallenge(e.browser, ana.email, ana.key)
		req["again"] = true
		return req
	}
	resp, body = e.web("POST", "/api/login", again())
	expect(t, resp, body, http.StatusOK)
	e.clk.advance(db.SessionKept)
	resp, body = e.web("POST", "/api/login", again())
	expect(t, resp, body, http.StatusUnauthorized)
	if err := e.db.PruneSessions(); err != nil {
		t.Fatal(err)
	}
	if l, _ := e.db.Sessions(e.accountID(ana.email), ""); len(l) != 0 {
		t.Fatalf("kept: %+v", l)
	}
}

func (e *cloudEnv) accountID(email string) string {
	e.t.Helper()
	a, err := e.db.AccountByEmail(email)
	if err != nil {
		e.t.Fatal(err)
	}
	return a.ID
}

// On your own server, each browser says the address it signed in at: at home,
// or through a public one.
func TestBrowserHost(t *testing.T) {
	e := newTestEnv(t, 1<<20, nil)
	e.setUp()
	for _, host := range []string{"192.168.1.10:8443", "clips.example.com"} {
		resp, body := e.web("POST", "/api/login", e.signedChallengeFor(proofLogin, e.key), "Host", host)
		expect(t, resp, body, http.StatusOK)
		resp, body = e.web("GET", "/api/browsers", nil, "Host", host) // its cookies are that address's
		expect(t, resp, body, http.StatusOK)
		if got := decode[browserList](t, body).Browsers; len(got) == 0 || !got[0].Current || got[0].Host != host {
			t.Fatalf("signed in at %s: %+v", host, got)
		}
	}
}
