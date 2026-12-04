package relay

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"crosscopypaste/server/internal/db"
)

const (
	testCAPEM = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	testCASum = "zPcjgKYqI1-_VHTCqF9vaNChOY8traGxnfN-ENSupyM" // its SHA-256
)

type testEnv struct {
	t       *testing.T
	srv     *httptest.Server
	browser *http.Client // keeps cookies, like a browser
	plain   *http.Client // no cookies, like a device
	store   *Store
	db      *db.DB
	auth    *Auth
	clk     *fakeClock
	logs    *logBuffer
	key     ed25519.PrivateKey // the owner's login key
	server  *Server
}

// newTestEnv starts a server; opts can change it before it starts.
func newTestEnv(t *testing.T, maxBytes int64, web http.Handler, opts ...func(*Server)) *testEnv {
	t.Helper()
	e := &testEnv{t: t, logs: &logBuffer{}}
	e.store, e.clk = newTestStore(10 * time.Minute)
	var err error
	e.db, err = db.Open(filepath.Join(t.TempDir(), db.FileName), e.clk.now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.db.Close() })
	e.auth = NewAuth(e.clk.now, e.logs.logf)
	e.auth.NewSetupCode("open the web UI")
	_, e.key, _ = ed25519.GenerateKey(nil)
	s := &Server{store: e.store, db: e.db, auth: e.auth, limits: newLimiter(e.clk.now), unlocks: newUnlocks(e.clk.now), web: web, maxBytes: maxBytes, caPEM: []byte(testCAPEM), caSum: certSum([]byte(testCAPEM)), version: "test", logf: e.logs.logf,
		localHosts: []string{"192.168.1.10", "localhost", "127.0.0.1"}}
	for _, o := range opts {
		o(s)
	}
	e.server = s
	e.srv = httptest.NewTLSServer(s.Handler())
	t.Cleanup(e.srv.Close)
	e.plain = e.srv.Client()
	jar, _ := cookiejar.New(nil)
	e.browser = &http.Client{Transport: e.plain.Transport, Jar: jar}
	return e
}

// request sends body (a string as is, anything else as JSON); headers
// alternate name and value ("Host" sets the request's Host).
func (e *testEnv) request(c *http.Client, method, path string, body any, headers ...string) (*http.Response, string) {
	e.t.Helper()
	var r io.Reader
	contentType := ""
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		j, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		r, contentType = bytes.NewReader(j), "application/json"
	}
	req, err := http.NewRequest(method, e.srv.URL+path, r)
	if err != nil {
		e.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
		} else {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func (e *testEnv) web(method, path string, body any, headers ...string) (*http.Response, string) {
	e.t.Helper()
	return e.request(e.browser, method, path, body, headers...)
}

func (e *testEnv) device(token, method, path string, body any, headers ...string) (*http.Response, string) {
	e.t.Helper()
	return e.request(e.plain, method, path, body, append([]string{"Authorization", "Bearer " + token}, headers...)...)
}

func expect(t *testing.T, resp *http.Response, body string, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d (%s)", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, want, body)
	}
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("bad JSON %q: %v", body, err)
	}
	return v
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// testWrappedKey stands in for the content key, wrapped by the browser.
var testWrappedKey = b64url(bytes.Repeat([]byte{3}, wrappedKeySize))

func (e *testEnv) setUp() {
	e.t.Helper()
	resp, body := e.web("POST", "/api/setup", map[string]string{
		"code":       e.logs.lastSetupCode(e.t),
		"publicKey":  b64url(e.key.Public().(ed25519.PublicKey)),
		"wrappedKey": testWrappedKey,
	})
	expect(e.t, resp, body, http.StatusNoContent)
}

// signedChallengeFor signs a fresh challenge the way the web UI does.
func (e *testEnv) signedChallengeFor(purpose string, key ed25519.PrivateKey) map[string]string {
	e.t.Helper()
	resp, body := e.web("POST", "/api/login/start", map[string]string{})
	expect(e.t, resp, body, http.StatusOK)
	start := decode[struct {
		Challenge string          `json:"challenge"`
		KDF       json.RawMessage `json:"kdf"`
	}](e.t, body)
	if string(start.KDF) != kdfSecret {
		e.t.Fatalf("kdf: %s", start.KDF)
	}
	c := start.Challenge
	return map[string]string{"challenge": c, "signature": b64url(ed25519.Sign(key, proofMessage(purpose, c)))}
}

func (e *testEnv) signIn(key ed25519.PrivateKey) (*http.Response, string) {
	e.t.Helper()
	return e.web("POST", "/api/login", e.signedChallengeFor(proofLogin, key))
}

// addDeviceCode adds a device in the web UI and returns its setup token (what
// its setup code carries).
// testSetupKey is the content key as a setup code's: the server can't tell.
var testSetupKey = b64url(bytes.Repeat([]byte{7}, wrappedKeySize))

func (e *testEnv) addDeviceCode(name string) (id, setupToken string) {
	e.t.Helper()
	resp, body := e.web("POST", "/api/devices", map[string]string{"name": name, "wrappedKey": testSetupKey})
	expect(e.t, resp, body, http.StatusCreated)
	out := decode[struct {
		Device deviceJSON `json:"device"`
		Token  string     `json:"token"`
	}](e.t, body)
	return out.Device.ID, out.Token
}

// addDevice adds a device and claims its own token, as an app does.
func (e *testEnv) addDevice(name string) (id, token string) {
	e.t.Helper()
	id, setup := e.addDeviceCode(name)
	resp, body := e.device(setup, "POST", "/device/claim", nil)
	expect(e.t, resp, body, http.StatusOK)
	return id, decode[map[string]string](e.t, body)["token"]
}

// deviceSelf is what GET /device and PATCH /device answer.
type deviceSelf struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Via     string  `json:"via"`
	Plan    string  `json:"plan"`
	Limits  limits  `json:"limits"`
	Email   string  `json:"email"`
	Premium *limits `json:"premium"`
	Count   int     `json:"deviceCount"`
}

type status struct {
	Mode     string  `json:"mode"`
	SetUp    bool    `json:"setUp"`
	SignedIn bool    `json:"signedIn"`
	Version  string  `json:"version"`
	Plan     string  `json:"plan"`
	Email    string  `json:"email"`
	Limits   *limits `json:"limits"`
	Premium  *limits `json:"premium"`
	Price    string  `json:"price"`
}

func (e *testEnv) status() status {
	e.t.Helper()
	resp, body := e.web("GET", "/api/status", nil)
	expect(e.t, resp, body, http.StatusOK)
	return decode[status](e.t, body)
}

func clipBody(data string, chars int) map[string]any {
	return map[string]any{"iv": b64url(bytes.Repeat([]byte{7}, ivSize)), "data": b64url([]byte(data)), "chars": chars}
}

func TestSetupAndSignIn(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	if s := e.status(); s.Mode != "self-hosted" || s.SetUp || s.SignedIn || s.Version != "test" || s.Limits != nil {
		t.Fatalf("status before setup: %+v", s)
	}
	resp, body := e.web("POST", "/api/login/start", map[string]string{})
	expect(t, resp, body, http.StatusConflict)

	pub := b64url(e.key.Public().(ed25519.PublicKey))
	setup := func(code, publicKey, wrappedKey string) (*http.Response, string) {
		return e.web("POST", "/api/setup", map[string]string{"code": code, "publicKey": publicKey, "wrappedKey": wrappedKey})
	}
	resp, body = setup("0000-000", pub, testWrappedKey)
	expect(t, resp, body, http.StatusBadRequest)
	resp, body = setup(e.logs.lastSetupCode(t), pub, testWrappedKey)
	expect(t, resp, body, http.StatusTooManyRequests) // straight after a wrong code
	e.clk.advance(setupRetryDelay)
	resp, body = setup(e.logs.lastSetupCode(t), "AAEC", testWrappedKey)
	expect(t, resp, body, http.StatusBadRequest)
	resp, body = setup(e.logs.lastSetupCode(t), pub, "AAEC")
	expect(t, resp, body, http.StatusBadRequest)
	e.setUp()
	if s := e.status(); !s.SetUp || !s.SignedIn || s.Plan != "self-hosted" || s.Limits == nil || s.Limits.ClipBytes != 1024 || s.Limits.Devices != 0 {
		t.Fatalf("status after setup: %+v", s)
	}
	resp, body = setup("1234-5678", pub, testWrappedKey)
	expect(t, resp, body, http.StatusConflict)

	resp, body = e.web("POST", "/api/logout", map[string]string{})
	expect(t, resp, body, http.StatusNoContent)
	if e.status().SignedIn {
		t.Fatal("still signed in after signing out")
	}
	resp, body = e.web("GET", "/api/devices", nil)
	expect(t, resp, body, http.StatusUnauthorized)

	_, wrong, _ := ed25519.GenerateKey(nil)
	resp, body = e.signIn(wrong)
	expect(t, resp, body, http.StatusUnauthorized)
	e.clk.advance(loginRetryDelay)
	resp, body = e.signIn(e.key)
	expect(t, resp, body, http.StatusOK)
	if !e.status().SignedIn {
		t.Fatal("not signed in after a good signature")
	}
	if got := decode[map[string]string](t, body)["wrappedKey"]; got != testWrappedKey {
		t.Fatalf("signing in gave the wrapped key %q", got)
	}

	// The session cookie is only for this site and never readable by scripts.
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("session cookie: %+v", cookie)
	}
	// Sessions are kept in the database, so a restart doesn't sign anyone out.
	restarted := &Server{store: e.store, db: e.db, auth: NewAuth(e.clk.now, e.logs.logf), logf: e.logs.logf}
	req := httptest.NewRequest("GET", "/api/status", nil)
	req.AddCookie(cookie)
	if _, ok := restarted.session(req); !ok {
		t.Fatal("a restart signed the browser out")
	}
}

func TestBrowserAPINeedsSession(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	e.browser.Jar, _ = cookiejar.New(nil) // a different browser
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/devices"}, {"POST", "/api/devices"}, {"PATCH", "/api/devices/x"}, {"DELETE", "/api/devices/x"},
		{"GET", "/api/clip"}, {"PUT", "/api/clip"}, {"DELETE", "/api/clip"}, {"POST", "/api/secret"},
	} {
		resp, body := e.web(r.method, r.path, map[string]string{})
		expect(t, resp, body, http.StatusUnauthorized)
	}
}

func TestCrossSiteRequestsRejected(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	resp, body := e.web("POST", "/api/devices", map[string]string{"name": "x"}, "Sec-Fetch-Site", "cross-site")
	expect(t, resp, body, http.StatusForbidden)
	resp, body = e.web("DELETE", "/api/clip", nil, "Sec-Fetch-Site", "same-site")
	expect(t, resp, body, http.StatusForbidden)
	resp, body = e.web("POST", "/api/devices", "name=x", "Content-Type", "application/x-www-form-urlencoded")
	expect(t, resp, body, http.StatusUnsupportedMediaType)
	resp, body = e.web("POST", "/api/devices", map[string]string{"name": "x", "wrappedKey": testSetupKey}, "Sec-Fetch-Site", "same-origin")
	expect(t, resp, body, http.StatusCreated)
}

func TestSetupCodeWorksOnce(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	id, setup := e.addDeviceCode("Phone")

	resp, body := e.device(setup, "GET", "/device", nil)
	expect(t, resp, body, http.StatusUnauthorized) // the setup token isn't a device token

	resp, body = e.device(setup, "POST", "/device/claim", nil)
	expect(t, resp, body, http.StatusOK)
	first := decode[map[string]string](t, body)
	if first["id"] != id || first["name"] != "Phone" || len(first["token"]) != 43 || first["token"] == setup || first["wrappedKey"] != testSetupKey {
		t.Fatalf("claim: %v", first)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("claim Cache-Control = %q", cc)
	}

	// The answer got lost: claiming again gives a new token, and the first one goes.
	resp, body = e.device(setup, "POST", "/device/claim", nil)
	expect(t, resp, body, http.StatusOK)
	second := decode[map[string]string](t, body)["token"]
	resp, body = e.device(first["token"], "GET", "/device", nil)
	expect(t, resp, body, http.StatusUnauthorized)

	// Using its own token finishes setting up; the setup code is dead.
	resp, body = e.device(second, "GET", "/device", nil)
	expect(t, resp, body, http.StatusOK)
	resp, body = e.device(setup, "POST", "/device/claim", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	if !strings.Contains(body, "already used") {
		t.Errorf("reused code: %s", body)
	}
	resp, body = e.device(second, "GET", "/device", nil)
	expect(t, resp, body, http.StatusOK)

	// An unused code lapses.
	_, late := e.addDeviceCode("Late")
	e.clk.advance(db.SetupTTL)
	resp, body = e.device(late, "POST", "/device/claim", nil)
	expect(t, resp, body, http.StatusUnauthorized)

	for _, secret := range []string{setup, first["token"], second, late} {
		if strings.Contains(e.logs.String(), secret) {
			t.Fatal("a token was logged")
		}
	}
}

func TestPeekDoesntCountAsReceiving(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	_, token := e.addDevice("Laptop")
	resp, body := e.device(token, "PUT", "/clip", clipBody("sealed-bytes-from-laptop", 3))
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(token, "GET", "/clip?peek=1", nil)
	expect(t, resp, body, http.StatusOK)
	resp, body = e.web("GET", "/api/devices", nil)
	if dev := decode[struct {
		Devices []deviceJSON `json:"devices"`
	}](t, body).Devices[0]; dev.LastAction != "sent" {
		t.Fatalf("after a peek, last action = %q", dev.LastAction)
	}
}

func TestDevicesShowWhetherTheyAreLocal(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	_, token := e.addDevice("Laptop")
	devices := func() []deviceJSON {
		resp, body := e.web("GET", "/api/devices", nil)
		expect(t, resp, body, http.StatusOK)
		return decode[struct {
			Devices []deviceJSON `json:"devices"`
		}](t, body).Devices
	}
	for _, c := range []struct{ host, via string }{
		{"192.168.1.10:8443", "local"}, // an address in the server's certificate
		{"clips.example.com", "web"},   // a public one, like a Cloudflare Tunnel's
		{"LOCALHOST:8443", "local"},
	} {
		resp, body := e.device(token, "GET", "/device", nil, "Host", c.host)
		expect(t, resp, body, http.StatusOK)
		if got := decode[deviceSelf](t, body).Via; got != c.via {
			t.Errorf("GET /device at %s: via = %q, want %q", c.host, got, c.via)
		}
		if d := devices()[0]; d.Host != strings.ToLower(c.host) || d.Via != c.via {
			t.Errorf("device list after %s: host %q, via %q", c.host, d.Host, d.Via)
		}
	}
	resp, body := e.device(token, "PATCH", "/device", map[string]string{"name": "Work laptop"}, "Host", "clips.example.com")
	expect(t, resp, body, http.StatusOK)
	if got := decode[deviceSelf](t, body); got.Name != "Work laptop" || got.Via != "web" {
		t.Errorf("rename: %v", got)
	}
}

func TestCleanHost(t *testing.T) {
	for in, want := range map[string]string{
		"Clips.Example.com":               "clips.example.com",
		"192.168.1.10:8443":               "192.168.1.10:8443",
		"[::1]:8443":                      "[::1]:8443",
		"":                                "",
		"a b":                             "",
		"x<script>":                       "",
		strings.Repeat("a", maxHostLen+1): "",
	} {
		if got := cleanHost(in); got != want {
			t.Errorf("cleanHost(%q) = %q, want %q", in, got, want)
		}
	}
	s := &Server{localHosts: []string{"192.168.1.10", "tower.local", "::1", "localhost", "127.0.0.1"}}
	for host, want := range map[string]string{
		"192.168.1.10":      "local",
		"tower.local:8443":  "local",
		"[::1]:8443":        "local",
		"127.0.0.1:8443":    "local",
		"192.168.1.11:8443": "web",
		"clips.example.com": "web",
		"":                  "",
	} {
		if got := s.via(host); got != want {
			t.Errorf("via(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestDeviceFlow(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	id, token := e.addDevice("Phone")

	resp, body := e.web("GET", "/api/devices", nil)
	expect(t, resp, body, http.StatusOK)
	list := decode[struct {
		Devices []deviceJSON `json:"devices"`
		Now     time.Time    `json:"now"`
	}](t, body)
	if len(list.Devices) != 1 || !list.Devices[0].Pending || list.Devices[0].SetupExpires.IsZero() || !list.Now.Equal(e.clk.t) {
		t.Fatalf("devices: %+v", list)
	}

	resp, body = e.device(token, "GET", "/device", nil, "X-Ccopy-App", "android/0.2.0")
	expect(t, resp, body, http.StatusOK)
	if me := decode[deviceSelf](t, body); me.ID != id || me.Name != "Phone" || me.Plan != "self-hosted" || me.Limits.ClipBytes != 1024 || me.Limits.Devices != 0 {
		t.Fatalf("/device: %v", me)
	}

	resp, body = e.device(token, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusNoContent)

	// A device can rename itself.
	resp, body = e.device(token, "PATCH", "/device", map[string]string{"name": "  Pocket\tphone "})
	expect(t, resp, body, http.StatusOK)
	if me := decode[deviceSelf](t, body); me.Name != "Pocket phone" || me.Plan != "self-hosted" {
		t.Fatalf("self-rename: %v", me)
	}
	resp, body = e.device(token, "PATCH", "/device", map[string]string{"name": ""})
	expect(t, resp, body, http.StatusBadRequest)
	resp, body = e.device(token, "PATCH", "/device", "name=x", "Content-Type", "text/plain")
	expect(t, resp, body, http.StatusUnsupportedMediaType)
	resp, body = e.device(token, "POST", "/device", map[string]string{"name": "Phone"})
	expect(t, resp, body, http.StatusOK)

	resp, body = e.device(token, "PUT", "/clip", clipBody("sealed-bytes-from-phone", 5))
	expect(t, resp, body, http.StatusNoContent)

	e.clk.advance(30 * time.Second)
	resp, body = e.web("GET", "/api/clip", nil)
	expect(t, resp, body, http.StatusOK)
	got := decode[struct {
		Clip *clipReply `json:"clip"`
	}](t, body).Clip
	if got == nil || string(got.Data) != "sealed-bytes-from-phone" || got.Chars != 5 || got.ExpiresIn != 570 {
		t.Fatalf("web clip: %+v", got)
	}

	resp, body = e.web("PATCH", "/api/devices/"+id, map[string]string{"name": "Pixel"})
	expect(t, resp, body, http.StatusOK)
	resp, body = e.device(token, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusOK)
	if c := decode[clipReply](t, body); string(c.Data) != "sealed-bytes-from-phone" || len(c.IV) != ivSize {
		t.Fatalf("device clip: %+v", c)
	}

	resp, body = e.web("GET", "/api/devices", nil)
	dev := decode[struct {
		Devices []deviceJSON `json:"devices"`
	}](t, body).Devices[0]
	if dev.Pending || dev.App != "android/0.2.0" || dev.LastAction != "received" || dev.LastChars != 5 || !dev.LastSeen.Equal(e.clk.t) {
		t.Fatalf("device after use: %+v", dev)
	}

	resp, body = e.web("PATCH", "/api/devices/"+id, map[string]string{"name": "  "})
	expect(t, resp, body, http.StatusBadRequest)
	resp, body = e.web("PATCH", "/api/devices/nope", map[string]string{"name": "x"})
	expect(t, resp, body, http.StatusNotFound)

	resp, body = e.web("DELETE", "/api/devices/"+id, nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(token, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	if !strings.Contains(body, `"error"`) || resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("401 reply: %q %v", body, resp.Header)
	}
	if !strings.Contains(e.logs.String(), `device revoked: "Pixel"`) {
		t.Fatalf("revoke not logged:\n%s", e.logs)
	}
	if strings.Contains(e.logs.String(), token) {
		t.Fatal("a device token was logged")
	}
}

func TestDeviceAuthRequired(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	_, token := e.addDevice("Phone")
	for _, auth := range []string{"", "Bearer wrong", "Basic " + token, token, "Bearer"} {
		resp, body := e.request(e.plain, "GET", "/clip", nil, "Authorization", auth)
		expect(t, resp, body, http.StatusUnauthorized)
	}
	// A browser session is no use on the device API.
	resp, body := e.web("GET", "/clip", nil)
	expect(t, resp, body, http.StatusUnauthorized)
}

// TestDeviceRemovesItself: an app signing out. Self-hosted servers have no
// accounts to delete from a device.
func TestDeviceRemovesItself(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	_, token := e.addDevice("Phone")
	_, other := e.addDevice("Laptop")
	resp, body := e.device(token, "DELETE", "/device/account", nil)
	expect(t, resp, body, http.StatusNotFound)
	resp, body = e.device(token, "DELETE", "/device", nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(token, "GET", "/device", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.device(token, "DELETE", "/device", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.device(other, "GET", "/device", nil)
	expect(t, resp, body, http.StatusOK)
	if !strings.Contains(e.logs.String(), `device removed itself: "Phone"`) {
		t.Fatalf("not logged:\n%s", e.logs)
	}
}

func TestClipValidation(t *testing.T) {
	e := newTestEnv(t, 64, nil)
	e.setUp()
	_, token := e.addDevice("Phone")
	iv := b64url(make([]byte, ivSize))
	for name, tc := range map[string]struct {
		body any
		want int
	}{
		"not JSON":       {"raw text", http.StatusUnsupportedMediaType},
		"bad JSON":       {map[string]any{"iv": 5}, http.StatusBadRequest},
		"not base64url":  {map[string]any{"iv": "!!", "data": "AAAA"}, http.StatusBadRequest},
		"short iv":       {map[string]any{"iv": "AAAA", "data": b64url(make([]byte, 20))}, http.StatusBadRequest},
		"only a tag":     {map[string]any{"iv": iv, "data": b64url(make([]byte, tagSize))}, http.StatusBadRequest},
		"too large":      {map[string]any{"iv": iv, "data": b64url(make([]byte, 64+headerSize+tagSize+1))}, http.StatusRequestEntityTooLarge},
		"way too large":  {map[string]any{"iv": iv, "data": strings.Repeat("A", 4096)}, http.StatusRequestEntityTooLarge},
		"negative chars": {map[string]any{"iv": iv, "data": b64url(make([]byte, 20)), "chars": -1}, http.StatusBadRequest},
		"largest":        {map[string]any{"iv": iv, "data": b64url(make([]byte, 64+tagSize)), "chars": 64}, http.StatusNoContent},
		"padded":         {map[string]any{"iv": iv, "data": base64.URLEncoding.EncodeToString(make([]byte, 20))}, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			resp, body := e.device(token, "PUT", "/clip", tc.body)
			expect(t, resp, body, tc.want)
		})
	}
}

func TestWebClip(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	_, token := e.addDevice("Laptop")
	resp, body := e.web("GET", "/api/clip", nil)
	expect(t, resp, body, http.StatusOK)
	if strings.TrimSpace(body) != `{"clip":null}` {
		t.Fatalf("empty clip: %s", body)
	}
	resp, body = e.web("PUT", "/api/clip", clipBody("sealed-from-the-browser", 3))
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(token, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusOK)
	if c := decode[clipReply](t, body); string(c.Data) != "sealed-from-the-browser" {
		t.Fatalf("clip from the web UI: %+v", c)
	}
	resp, body = e.web("DELETE", "/api/clip", nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(token, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusNoContent)
}

// A self-hosted server allows CCOPY_MAX_DEVICES devices, counting those still
// setting up.
func TestDeviceLimit(t *testing.T) {
	e := newTestEnv(t, 1024, nil, func(s *Server) { s.maxDevices = 2 })
	e.setUp()
	if s := e.status(); s.Limits == nil || s.Limits.Devices != 2 {
		t.Fatalf("status: %+v", s)
	}
	e.addDevice("Phone")
	e.addDeviceCode("Laptop")
	resp, body := e.web("POST", "/api/devices", map[string]string{"name": "One too many", "wrappedKey": testSetupKey})
	expect(t, resp, body, http.StatusForbidden)
	if got := decode[map[string]any](t, body); got["limit"] != float64(2) || !strings.Contains(got["error"].(string), "CCOPY_MAX_DEVICES") {
		t.Fatalf("over the limit: %s", body)
	}
	e.clk.advance(db.SetupTTL) // the laptop's code lapses, freeing its place
	resp, body = e.web("POST", "/api/devices", map[string]string{"name": "Laptop", "wrappedKey": testSetupKey})
	expect(t, resp, body, http.StatusCreated)
}

// A server holding as many clips as its memory budget allows asks senders
// to try again later.
func TestStoreFull(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	_, token := e.addDevice("Laptop")
	e.store.mu.Lock()
	e.store.budget = 1 // nothing fits
	e.store.mu.Unlock()
	resp, body := e.device(token, "PUT", "/clip", clipBody("sealed-and-longer-than-a-tag", 6))
	expect(t, resp, body, http.StatusServiceUnavailable)
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	resp, body = e.web("PUT", "/api/clip", clipBody("sealed-and-longer-than-a-tag", 6))
	expect(t, resp, body, http.StatusServiceUnavailable)
}

func TestChangeSecret(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	e.setUp()
	_, token := e.addDevice("Phone")
	e.device(token, "PUT", "/clip", clipBody("old", 3))

	other, _ := cookiejar.New(nil)
	otherBrowser := &http.Client{Transport: e.plain.Transport, Jar: other}
	resp, body := e.request(otherBrowser, "POST", "/api/login", e.signedChallengeFor(proofLogin, e.key))
	expect(t, resp, body, http.StatusOK)

	_, newKey, _ := ed25519.GenerateKey(nil)
	newPub := b64url(newKey.Public().(ed25519.PublicKey))

	// A session alone isn't enough: it takes a signature with the current secret.
	newWrapped := b64url(bytes.Repeat([]byte{4}, wrappedKeySize))
	req := e.signedChallengeFor(proofSecret, newKey)
	req["publicKey"], req["wrappedKey"] = newPub, newWrapped
	resp, body = e.web("POST", "/api/secret", req)
	expect(t, resp, body, http.StatusUnauthorized)
	e.clk.advance(loginRetryDelay)

	// Nor is a signature for signing in enough.
	req = e.signedChallengeFor(proofLogin, e.key)
	req["publicKey"], req["wrappedKey"] = newPub, newWrapped
	resp, body = e.web("POST", "/api/secret", req)
	expect(t, resp, body, http.StatusUnauthorized)
	e.clk.advance(loginRetryDelay)

	req = e.signedChallengeFor(proofSecret, e.key)
	req["publicKey"], req["wrappedKey"] = newPub, newWrapped
	resp, body = e.web("POST", "/api/secret", req)
	expect(t, resp, body, http.StatusNoContent)

	if !e.status().SignedIn {
		t.Fatal("the browser that changed the secret was signed out")
	}
	resp, body = e.request(otherBrowser, "GET", "/api/devices", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.device(token, "GET", "/clip", nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.web("GET", "/api/clip", nil)
	if strings.TrimSpace(body) != `{"clip":null}` {
		t.Fatalf("clip survived the secret change: %s", body)
	}
	resp, body = e.signIn(e.key)
	expect(t, resp, body, http.StatusUnauthorized)
	e.clk.advance(loginRetryDelay)
	resp, body = e.signIn(newKey)
	expect(t, resp, body, http.StatusOK)
	if got := decode[map[string]string](t, body)["wrappedKey"]; got != newWrapped {
		t.Fatalf("after the change, signing in gave the wrapped key %q", got)
	}
}

// A setup code made at an address in the server's own certificate says which
// certificate that is; through a tunnel, there's nothing to say.
func TestAddDeviceSaysTheCertificate(t *testing.T) {
	for _, c := range []struct {
		host string
		pem  string
		want string
	}{
		{"192.168.1.10:8443", testCAPEM, testCASum},
		{"clips.example.com", testCAPEM, ""},
		{"192.168.1.10:8443", "", ""},
	} {
		e := newTestEnv(t, 1024, nil, func(s *Server) { s.caSum = certSum([]byte(c.pem)) })
		e.setUp()
		resp, body := e.web("GET", "/api/status", nil) // for its request's cookie: the jar has none for another Host
		expect(t, resp, body, http.StatusOK)
		resp, body = e.request(e.plain, "POST", "/api/devices", map[string]string{"name": "Phone", "wrappedKey": testSetupKey}, "Host", c.host, "Cookie", resp.Request.Header.Get("Cookie"))
		expect(t, resp, body, http.StatusCreated)
		if got := decode[struct{ CA string }](t, body).CA; got != c.want {
			t.Errorf("%s: ca = %q, want %q", c.host, got, c.want)
		}
	}
}

func TestHealthAndCA(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	resp, body := e.request(e.plain, "GET", "/healthz", nil)
	expect(t, resp, body, http.StatusOK)
	resp, body = e.request(e.plain, "GET", "/ca.crt", nil)
	expect(t, resp, body, http.StatusOK)
	if body != testCAPEM || resp.Header.Get("Content-Type") != "application/x-x509-ca-cert" {
		t.Fatalf("ca.crt: %q %v", body, resp.Header)
	}
	resp, body = e.request(e.plain, "GET", "/api/nothing", nil)
	expect(t, resp, body, http.StatusNotFound)
	if resp.Header.Get("X-Frame-Options") != "DENY" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("security headers: %v", resp.Header)
	}
}

var nonceInCSP = regexp.MustCompile(`style-src 'self' 'nonce-([A-Za-z0-9_-]+)'`)

func TestWebUI(t *testing.T) {
	files := fstest.MapFS{
		"index.html":                {Data: []byte(`<html><app-root ngCspNonce="CCOPY_CSP_NONCE"></app-root><script src="main-ABCD1234.js"></script></html>`)},
		"main-ABCD1234.js":          {Data: []byte("console.log(1)")},
		"media/font-WXYZ0987.woff2": {Data: []byte("font")},
		"favicon.svg":               {Data: []byte("<svg/>")},
		".gitkeep":                  {Data: nil},
		"media/.hidden":             {Data: nil},
	}
	e := newTestEnv(t, 1024, newWebUI(files))

	var nonces []string
	for _, page := range []string{"/", "/login", "/setup", "/guide", "/join", "/app", "/signup", "/reset", "/account"} {
		resp, body := e.request(e.plain, "GET", page, nil)
		expect(t, resp, body, http.StatusOK)
		m := nonceInCSP.FindStringSubmatch(resp.Header.Get("Content-Security-Policy"))
		if m == nil || !strings.Contains(body, `ngCspNonce="`+m[1]+`"`) || strings.Contains(body, cspNoncePlaceholder) {
			t.Fatalf("%s: CSP %q, body %q", page, resp.Header.Get("Content-Security-Policy"), body)
		}
		// Scripts only from the server itself or with this load's nonce (and WebAssembly, for Argon2id).
		if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "script-src 'self' 'nonce-"+m[1]+"' 'wasm-unsafe-eval';") || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s headers: %v", page, resp.Header)
		}
		nonces = append(nonces, m[1])
	}
	if nonces[0] == nonces[1] {
		t.Fatal("the nonce is reused")
	}

	resp, body := e.request(e.plain, "GET", "/main-ABCD1234.js", nil)
	expect(t, resp, body, http.StatusOK)
	if resp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" || !strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("hashed asset headers: %v", resp.Header)
	}
	resp, body = e.request(e.plain, "GET", "/media/font-WXYZ0987.woff2", nil)
	expect(t, resp, body, http.StatusOK)
	resp, body = e.request(e.plain, "GET", "/favicon.svg", nil)
	expect(t, resp, body, http.StatusOK)
	if resp.Header.Get("Cache-Control") != "public, max-age=3600" {
		t.Fatalf("unhashed asset headers: %v", resp.Header)
	}
	for _, p := range []string{"/index.html", "/.gitkeep", "/media/.hidden", "/media", "/media/", "/nope", "/login/extra", "/../etc/passwd"} {
		resp, body := e.request(e.plain, "GET", p, nil)
		expect(t, resp, body, http.StatusNotFound)
		if strings.Contains(body, "<html>") {
			t.Fatalf("%s: a program got a page", p)
		}
	}
	resp, body = e.request(e.plain, "POST", "/", "x")
	expect(t, resp, body, http.StatusMethodNotAllowed)
}

// Someone who opens a page that doesn't exist gets a page saying so: the web
// app's, or (outside the web app, on the Cloud) the website's.
func TestNotFoundPage(t *testing.T) {
	ui := newWebUI(fstest.MapFS{"index.html": {Data: []byte("<html>the web app</html>")}})
	get := func(path string) (int, string) {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
		w := httptest.NewRecorder()
		ui.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, p := range []string{"/nope", "/app/nope"} {
		if code, body := get(p); code != http.StatusNotFound || !strings.Contains(body, "the web app") {
			t.Errorf("%s: %d %q", p, code, body)
		}
	}
	ui.notFound = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "the website", http.StatusNotFound) })
	for p, want := range map[string]string{"/nope": "the website", "/nope/app": "the website", "/app/nope": "the web app", "/login/extra": "the web app"} {
		if code, body := get(p); code != http.StatusNotFound || !strings.Contains(body, want) {
			t.Errorf("%s: %d %q, want %s", p, code, body, want)
		}
	}
}

func TestWebUIMissing(t *testing.T) {
	e := newTestEnv(t, 1024, newWebUI(fstest.MapFS{".gitkeep": {}}))
	resp, body := e.request(e.plain, "GET", "/", nil)
	expect(t, resp, body, http.StatusServiceUnavailable)
	if !strings.Contains(body, "without its web UI") {
		t.Fatalf("body: %q", body)
	}
}
