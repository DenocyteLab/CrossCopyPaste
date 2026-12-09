package owner_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"crosscopypaste/server/internal/auth"
	"crosscopypaste/server/internal/owner"
	"crosscopypaste/server/internal/relay"
	"crosscopypaste/server/internal/relaytest"
	"crosscopypaste/server/internal/store"
	"crosscopypaste/server/internal/webui"
)

// env is a self-hosted test server, with its owner's sign-in key.
type env struct {
	*relaytest.Env
	key ed25519.PrivateKey
}

// newEnv starts a self-hosted server whose clips may be maxBytes, serving
// web (nil: the build this binary carries); tune can change its options.
func newEnv(t *testing.T, maxBytes int64, web http.Handler, tune ...func(*owner.Options, *relay.Options)) *env {
	t.Helper()
	opts := owner.Options{MaxBytes: maxBytes}
	var o *owner.Owner
	e := &env{}
	e.Env = relaytest.New(t, relaytest.Config{
		Accounts: func(*store.DB) relay.Accounts {
			for _, f := range tune {
				f(&opts, &relay.Options{})
			}
			o = owner.New(opts)
			return o
		},
		Tune: func(r *relay.Options) {
			if web != nil {
				r.Web = web
			}
			for _, f := range tune {
				f(&owner.Options{}, r)
			}
		},
	})
	o.Announce("https://localhost") // prints the setup code
	_, e.key, _ = ed25519.GenerateKey(nil)
	return e
}

// setUp finishes the first run with the setup code from the log, as the
// owner does in the web app.
func (e *env) setUp() {
	e.T.Helper()
	resp, body := e.Web("POST", "/api/setup", map[string]string{
		"code":       e.Logs.LastSetupCode(e.T),
		"publicKey":  relaytest.B64URL(e.key.Public().(ed25519.PublicKey)),
		"wrappedKey": relaytest.WrappedKey,
	})
	relaytest.Expect(e.T, resp, body, http.StatusNoContent)
}

// signedChallengeFor signs a fresh challenge the way the web UI does.
func (e *env) signedChallengeFor(purpose string, key ed25519.PrivateKey) map[string]string {
	e.T.Helper()
	resp, body := e.Web("POST", "/api/login/start", map[string]string{})
	relaytest.Expect(e.T, resp, body, http.StatusOK)
	start := relaytest.Decode[struct {
		Challenge string          `json:"challenge"`
		KDF       json.RawMessage `json:"kdf"`
	}](e.T, body)
	if string(start.KDF) != owner.KDF {
		e.T.Fatalf("kdf: %s", start.KDF)
	}
	c := start.Challenge
	return map[string]string{"challenge": c, "signature": relaytest.B64URL(ed25519.Sign(key, auth.ProofMessage(purpose, c)))}
}

func (e *env) signIn(key ed25519.PrivateKey) (*http.Response, string) {
	e.T.Helper()
	return e.Web("POST", "/api/login", e.signedChallengeFor(auth.ProofLogin, key))
}

var nonceInCSP = regexp.MustCompile(`style-src 'self' 'nonce-([A-Za-z0-9_-]+)'`)

func TestSetupAndSignIn(t *testing.T) {
	e := newEnv(t, 1024, nil)
	if s := e.Status(); s.Mode != "self-hosted" || s.SetUp || s.SignedIn || s.Version != "test" || s.Limits != nil {
		t.Fatalf("status before setup: %+v", s)
	}
	resp, body := e.Web("POST", "/api/login/start", map[string]string{})
	relaytest.Expect(t, resp, body, http.StatusConflict)

	pub := relaytest.B64URL(e.key.Public().(ed25519.PublicKey))
	setup := func(code, publicKey, wrappedKey string) (*http.Response, string) {
		return e.Web("POST", "/api/setup", map[string]string{"code": code, "publicKey": publicKey, "wrappedKey": wrappedKey})
	}
	resp, body = setup("0000-000", pub, relaytest.WrappedKey)
	relaytest.Expect(t, resp, body, http.StatusBadRequest)
	resp, body = setup("0000-0000-0000", pub, relaytest.WrappedKey)
	relaytest.Expect(t, resp, body, http.StatusTooManyRequests) // a wrong one straight after a wrong one
	resp, body = setup(e.Logs.LastSetupCode(t), "AAEC", relaytest.WrappedKey)
	relaytest.Expect(t, resp, body, http.StatusBadRequest)
	resp, body = setup(e.Logs.LastSetupCode(t), pub, "AAEC")
	relaytest.Expect(t, resp, body, http.StatusBadRequest)
	e.setUp() // the right one gets through straight away
	if s := e.Status(); !s.SetUp || !s.SignedIn || s.Plan != "self-hosted" || s.Limits == nil || s.Limits.ClipBytes != 1024 || s.Limits.Devices != 0 {
		t.Fatalf("status after setup: %+v", s)
	}
	resp, body = setup("1234-5678", pub, relaytest.WrappedKey)
	relaytest.Expect(t, resp, body, http.StatusConflict)

	resp, body = e.Web("POST", "/api/logout", map[string]string{})
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	if e.Status().SignedIn {
		t.Fatal("still signed in after signing out")
	}
	resp, body = e.Web("GET", "/api/devices", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)

	_, wrong, _ := ed25519.GenerateKey(nil)
	resp, body = e.signIn(wrong)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	e.Clock.Advance(auth.LoginRetryDelay)
	resp, body = e.signIn(e.key)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if !e.Status().SignedIn {
		t.Fatal("not signed in after a good signature")
	}
	if got := relaytest.Decode[map[string]string](t, body)["wrappedKey"]; got != relaytest.WrappedKey {
		t.Fatalf("signing in gave the wrapped key %q", got)
	}

	// The session cookie is only for this site and never readable by scripts.
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "ccopy_session" {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("session cookie: %+v", cookie)
	}
	// Sessions are kept in the database, so a restart doesn't sign anyone out.
	if _, err := e.DB.Session(cookie.Value); err != nil {
		t.Fatal("a restart signed the browser out")
	}
}

func TestBrowserAPINeedsSession(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	e.Browser.Jar, _ = cookiejar.New(nil) // a different browser
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/devices"}, {"POST", "/api/devices"}, {"PATCH", "/api/devices/x"}, {"DELETE", "/api/devices/x"},
		{"GET", "/api/clip"}, {"PUT", "/api/clip"}, {"DELETE", "/api/clip"}, {"POST", "/api/secret"},
	} {
		resp, body := e.Web(r.method, r.path, map[string]string{})
		relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	}
}

func TestCrossSiteRequestsRejected(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	resp, body := e.Web("POST", "/api/devices", map[string]string{"name": "x"}, "Sec-Fetch-Site", "cross-site")
	relaytest.Expect(t, resp, body, http.StatusForbidden)
	resp, body = e.Web("DELETE", "/api/clip", nil, "Sec-Fetch-Site", "same-site")
	relaytest.Expect(t, resp, body, http.StatusForbidden)
	resp, body = e.Web("POST", "/api/devices", "name=x", "Content-Type", "application/x-www-form-urlencoded")
	relaytest.Expect(t, resp, body, http.StatusUnsupportedMediaType)
	resp, body = e.Web("POST", "/api/devices", map[string]string{"name": "x", "wrappedKey": relaytest.SetupKey}, "Sec-Fetch-Site", "same-origin")
	relaytest.Expect(t, resp, body, http.StatusCreated)
}

func TestSetupCodeWorksOnce(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	id, setup := e.AddDeviceCode("Phone")

	resp, body := e.Device(setup, "GET", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized) // the setup token isn't a device token

	resp, body = e.Device(setup, "POST", "/device/claim", relaytest.Claim("phone"))
	relaytest.Expect(t, resp, body, http.StatusOK)
	first := relaytest.Decode[map[string]string](t, body)
	if first["id"] != id || first["name"] != "Phone" || len(first["token"]) != 43 || first["token"] == setup || first["wrappedKey"] != relaytest.SetupKey {
		t.Fatalf("claim: %v", first)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("claim Cache-Control = %q", cc)
	}

	// The answer got lost: claiming again gives a new token, and the first one goes.
	resp, body = e.Device(setup, "POST", "/device/claim", relaytest.Claim("phone"))
	relaytest.Expect(t, resp, body, http.StatusOK)
	second := relaytest.Decode[map[string]string](t, body)["token"]
	resp, body = e.Device(first["token"], "GET", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)

	// Someone else who copied the code is refused, and it's said.
	resp, body = e.Device(setup, "POST", "/device/claim", relaytest.Claim("someone else"))
	relaytest.Expect(t, resp, body, http.StatusConflict)
	if !strings.Contains(strings.Join(e.Problems(), "\n"), "setup-code-refused reason=claimed-by-another-app") {
		t.Fatalf("not said: %v", e.Problems())
	}
	resp, body = e.Device(setup, "POST", "/device/claim", nil)
	relaytest.Expect(t, resp, body, http.StatusBadRequest) // an app that doesn't send one is too old

	// Using its own token finishes setting up; the setup code is dead.
	resp, body = e.Device(second, "GET", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	resp, body = e.Device(setup, "POST", "/device/claim", relaytest.Claim("phone"))
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	if !strings.Contains(body, "already used") {
		t.Errorf("reused code: %s", body)
	}
	resp, body = e.Device(second, "GET", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)

	// An unused code lapses.
	_, late := e.AddDeviceCode("Late")
	e.Clock.Advance(store.SetupTTL)
	resp, body = e.Device(late, "POST", "/device/claim", relaytest.Claim("phone"))
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)

	for _, secret := range []string{setup, first["token"], second, late} {
		if strings.Contains(e.Logs.String(), secret) {
			t.Fatal("a token was logged")
		}
	}
}

func TestPeekDoesntCountAsReceiving(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	_, token := e.AddDevice("Laptop")
	resp, body := e.Device(token, "PUT", "/clip", relaytest.ClipBody("sealed-bytes-from-laptop", 3))
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	resp, body = e.Device(token, "GET", "/clip?peek=1", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	resp, body = e.Web("GET", "/api/devices", nil)
	if dev := relaytest.Decode[struct {
		Devices []relay.DeviceJSON `json:"devices"`
	}](t, body).Devices[0]; dev.LastAction != "sent" {
		t.Fatalf("after a peek, last action = %q", dev.LastAction)
	}
}

func TestDevicesShowWhetherTheyAreLocal(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	_, token := e.AddDevice("Laptop")
	devices := func() []relay.DeviceJSON {
		resp, body := e.Web("GET", "/api/devices", nil)
		relaytest.Expect(t, resp, body, http.StatusOK)
		return relaytest.Decode[struct {
			Devices []relay.DeviceJSON `json:"devices"`
		}](t, body).Devices
	}
	for _, c := range []struct{ host, via string }{
		{"192.168.1.10:8443", "local"}, // an address in the server's certificate
		{"clips.example.com", "web"},   // a public one, like a Cloudflare Tunnel's
		{"LOCALHOST:8443", "local"},
	} {
		resp, body := e.Device(token, "GET", "/device", nil, "Host", c.host)
		relaytest.Expect(t, resp, body, http.StatusOK)
		if got := relaytest.Decode[relaytest.DeviceSelf](t, body).Via; got != c.via {
			t.Errorf("GET /device at %s: via = %q, want %q", c.host, got, c.via)
		}
		if d := devices()[0]; d.Host != strings.ToLower(c.host) || d.Via != c.via {
			t.Errorf("device list after %s: host %q, via %q", c.host, d.Host, d.Via)
		}
	}
	resp, body := e.Device(token, "PATCH", "/device", map[string]string{"name": "Work laptop"}, "Host", "clips.example.com")
	relaytest.Expect(t, resp, body, http.StatusOK)
	if got := relaytest.Decode[relaytest.DeviceSelf](t, body); got.Name != "Work laptop" || got.Via != "web" {
		t.Errorf("rename: %v", got)
	}
}

func TestDeviceFlow(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	id, token := e.AddDevice("Phone")

	resp, body := e.Web("GET", "/api/devices", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	list := relaytest.Decode[struct {
		Devices []relay.DeviceJSON `json:"devices"`
		Now     time.Time          `json:"now"`
	}](t, body)
	if len(list.Devices) != 1 || !list.Devices[0].Pending || list.Devices[0].SetupExpires.IsZero() || !list.Now.Equal(e.Clock.Now()) {
		t.Fatalf("devices: %+v", list)
	}

	resp, body = e.Device(token, "GET", "/device", nil, "X-Ccopy-App", "android/0.2.0")
	relaytest.Expect(t, resp, body, http.StatusOK)
	if me := relaytest.Decode[relaytest.DeviceSelf](t, body); me.ID != id || me.Name != "Phone" || me.Plan != "self-hosted" || me.Limits.ClipBytes != 1024 || me.Limits.Devices != 0 {
		t.Fatalf("/device: %v", me)
	}

	resp, body = e.Device(token, "GET", "/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusNoContent)

	// A device can rename itself.
	resp, body = e.Device(token, "PATCH", "/device", map[string]string{"name": "  Pocket\tphone "})
	relaytest.Expect(t, resp, body, http.StatusOK)
	if me := relaytest.Decode[relaytest.DeviceSelf](t, body); me.Name != "Pocket phone" || me.Plan != "self-hosted" {
		t.Fatalf("self-rename: %v", me)
	}
	resp, body = e.Device(token, "PATCH", "/device", map[string]string{"name": ""})
	relaytest.Expect(t, resp, body, http.StatusBadRequest)
	resp, body = e.Device(token, "PATCH", "/device", "name=x", "Content-Type", "text/plain")
	relaytest.Expect(t, resp, body, http.StatusUnsupportedMediaType)
	resp, body = e.Device(token, "POST", "/device", map[string]string{"name": "Phone"})
	relaytest.Expect(t, resp, body, http.StatusOK)

	resp, body = e.Device(token, "PUT", "/clip", relaytest.ClipBody("sealed-bytes-from-phone", 5))
	relaytest.Expect(t, resp, body, http.StatusNoContent)

	e.Clock.Advance(30 * time.Second)
	resp, body = e.Web("GET", "/api/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	got := relaytest.Decode[struct {
		Clip *relay.ClipReply `json:"clip"`
	}](t, body).Clip
	if got == nil || string(got.Data) != "sealed-bytes-from-phone" || got.Chars != 5 || got.ExpiresIn != 570 {
		t.Fatalf("web clip: %+v", got)
	}

	resp, body = e.Web("PATCH", "/api/devices/"+id, map[string]string{"name": "Pixel"})
	relaytest.Expect(t, resp, body, http.StatusOK)
	resp, body = e.Device(token, "GET", "/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if c := relaytest.Decode[relay.ClipReply](t, body); string(c.Data) != "sealed-bytes-from-phone" || len(c.IV) != 12 {
		t.Fatalf("device clip: %+v", c)
	}

	resp, body = e.Web("GET", "/api/devices", nil)
	dev := relaytest.Decode[struct {
		Devices []relay.DeviceJSON `json:"devices"`
	}](t, body).Devices[0]
	if dev.Pending || dev.App != "android/0.2.0" || dev.LastAction != "received" || dev.LastChars != 5 || !dev.LastSeen.Equal(e.Clock.Now()) {
		t.Fatalf("device after use: %+v", dev)
	}

	resp, body = e.Web("PATCH", "/api/devices/"+id, map[string]string{"name": "  "})
	relaytest.Expect(t, resp, body, http.StatusBadRequest)
	resp, body = e.Web("PATCH", "/api/devices/nope", map[string]string{"name": "x"})
	relaytest.Expect(t, resp, body, http.StatusNotFound)

	resp, body = e.Web("DELETE", "/api/devices/"+id, nil)
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	resp, body = e.Device(token, "GET", "/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	if !strings.Contains(body, `"error"`) || resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("401 reply: %q %v", body, resp.Header)
	}
	if !strings.Contains(e.Logs.String(), `device revoked: "Pixel"`) {
		t.Fatalf("revoke not logged:\n%s", e.Logs)
	}
	if strings.Contains(e.Logs.String(), token) {
		t.Fatal("a device token was logged")
	}
}

func TestDeviceAuthRequired(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	_, token := e.AddDevice("Phone")
	for _, auth := range []string{"", "Bearer wrong", "Basic " + token, token, "Bearer"} {
		resp, body := e.Request(e.Plain, "GET", "/clip", nil, "Authorization", auth)
		relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	}
	// A browser session is no use on the device API.
	resp, body := e.Web("GET", "/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
}

// TestDeviceRemovesItself: an app signing out. Self-hosted servers have no
// accounts to delete from a device.
func TestDeviceRemovesItself(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	_, token := e.AddDevice("Phone")
	_, other := e.AddDevice("Laptop")
	resp, body := e.Device(token, "DELETE", "/device/account", nil)
	relaytest.Expect(t, resp, body, http.StatusNotFound)
	resp, body = e.Device(token, "DELETE", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	resp, body = e.Device(token, "GET", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.Device(token, "DELETE", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.Device(other, "GET", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if !strings.Contains(e.Logs.String(), `device removed itself: "Phone"`) {
		t.Fatalf("not logged:\n%s", e.Logs)
	}
}

// suspendable is a self-hosted owner whose account can be suspended, like a
// Cloud account.
type suspendable struct {
	*owner.Owner
	suspended atomic.Bool
}

func (s *suspendable) Allowed(account string) error {
	if s.suspended.Load() {
		return relay.SuspendedError{}
	}
	return s.Owner.Allowed(account)
}

// A suspended account's device can still remove itself (an app signing out);
// everything else gets 403.
func TestSuspendedDeviceRemovesItself(t *testing.T) {
	var acc *suspendable
	e := &env{}
	e.Env = relaytest.New(t, relaytest.Config{Accounts: func(*store.DB) relay.Accounts {
		acc = &suspendable{Owner: owner.New(owner.Options{MaxBytes: 1024})}
		return acc
	}})
	acc.Announce("https://localhost")
	_, e.key, _ = ed25519.GenerateKey(nil)
	e.setUp()
	_, token := e.AddDevice("Phone")
	acc.suspended.Store(true)
	resp, body := e.Device(token, "GET", "/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusForbidden)
	resp, body = e.Device(token, "PATCH", "/device", map[string]string{"name": "Tablet"})
	relaytest.Expect(t, resp, body, http.StatusForbidden)
	resp, body = e.Device(token, "DELETE", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	acc.suspended.Store(false)
	resp, body = e.Device(token, "GET", "/device", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
}

func TestClipValidation(t *testing.T) {
	e := newEnv(t, 64, nil)
	e.setUp()
	_, token := e.AddDevice("Phone")
	iv := relaytest.B64URL(make([]byte, 12))
	for name, tc := range map[string]struct {
		body any
		want int
	}{
		"not JSON":       {"raw text", http.StatusUnsupportedMediaType},
		"bad JSON":       {map[string]any{"iv": 5}, http.StatusBadRequest},
		"not base64url":  {map[string]any{"iv": "!!", "data": "AAAA"}, http.StatusBadRequest},
		"short iv":       {map[string]any{"iv": "AAAA", "data": relaytest.B64URL(make([]byte, 20))}, http.StatusBadRequest},
		"only a tag":     {map[string]any{"iv": iv, "data": relaytest.B64URL(make([]byte, relay.TagSize))}, http.StatusBadRequest},
		"too large":      {map[string]any{"iv": iv, "data": relaytest.B64URL(make([]byte, 64+relay.HeaderSize+relay.TagSize+1))}, http.StatusRequestEntityTooLarge},
		"way too large":  {map[string]any{"iv": iv, "data": strings.Repeat("A", 4096)}, http.StatusRequestEntityTooLarge},
		"negative chars": {map[string]any{"iv": iv, "data": relaytest.B64URL(make([]byte, 20)), "chars": -1}, http.StatusBadRequest},
		"largest":        {map[string]any{"iv": iv, "data": relaytest.B64URL(make([]byte, 64+relay.TagSize)), "chars": 64}, http.StatusNoContent},
		"padded":         {map[string]any{"iv": iv, "data": base64.URLEncoding.EncodeToString(make([]byte, 20))}, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			resp, body := e.Device(token, "PUT", "/clip", tc.body)
			relaytest.Expect(t, resp, body, tc.want)
		})
	}
}

func TestWebClip(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	_, token := e.AddDevice("Laptop")
	resp, body := e.Web("GET", "/api/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if strings.TrimSpace(body) != `{"clip":null}` {
		t.Fatalf("empty clip: %s", body)
	}
	resp, body = e.Web("PUT", "/api/clip", relaytest.ClipBody("sealed-from-the-browser", 3))
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	resp, body = e.Device(token, "GET", "/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if c := relaytest.Decode[relay.ClipReply](t, body); string(c.Data) != "sealed-from-the-browser" {
		t.Fatalf("clip from the web UI: %+v", c)
	}
	resp, body = e.Web("DELETE", "/api/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	resp, body = e.Device(token, "GET", "/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusNoContent)
}

// A self-hosted server allows CCOPY_MAX_DEVICES devices, counting those still
// setting up.
func TestDeviceLimit(t *testing.T) {
	e := newEnv(t, 1024, nil, func(o *owner.Options, _ *relay.Options) { o.MaxDevices = 2 })
	e.setUp()
	if s := e.Status(); s.Limits == nil || s.Limits.Devices != 2 {
		t.Fatalf("status: %+v", s)
	}
	e.AddDevice("Phone")
	e.AddDeviceCode("Laptop")
	resp, body := e.Web("POST", "/api/devices", map[string]string{"name": "One too many", "wrappedKey": relaytest.SetupKey})
	relaytest.Expect(t, resp, body, http.StatusForbidden)
	if got := relaytest.Decode[map[string]any](t, body); got["limit"] != float64(2) || !strings.Contains(got["error"].(string), "CCOPY_MAX_DEVICES") {
		t.Fatalf("over the limit: %s", body)
	}
	e.Clock.Advance(store.SetupTTL) // the laptop's code lapses, freeing its place
	resp, body = e.Web("POST", "/api/devices", map[string]string{"name": "Laptop", "wrappedKey": relaytest.SetupKey})
	relaytest.Expect(t, resp, body, http.StatusCreated)
}

// A server holding as many clips as its memory budget allows asks senders
// to try again later.
func TestStoreFull(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	_, token := e.AddDevice("Laptop")
	e.Server.Clips().SetLimits(10*time.Minute, 1) // nothing fits
	resp, body := e.Device(token, "PUT", "/clip", relaytest.ClipBody("sealed-and-longer-than-a-tag", 6))
	relaytest.Expect(t, resp, body, http.StatusServiceUnavailable)
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	resp, body = e.Web("PUT", "/api/clip", relaytest.ClipBody("sealed-and-longer-than-a-tag", 6))
	relaytest.Expect(t, resp, body, http.StatusServiceUnavailable)
}

func TestChangeSecret(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	_, token := e.AddDevice("Phone")
	e.Device(token, "PUT", "/clip", relaytest.ClipBody("old", 3))

	other, _ := cookiejar.New(nil)
	otherBrowser := &http.Client{Transport: e.Plain.Transport, Jar: other}
	resp, body := e.Request(otherBrowser, "POST", "/api/login", e.signedChallengeFor(auth.ProofLogin, e.key))
	relaytest.Expect(t, resp, body, http.StatusOK)

	_, newKey, _ := ed25519.GenerateKey(nil)
	newPub := relaytest.B64URL(newKey.Public().(ed25519.PublicKey))

	// A session alone isn't enough: it takes a signature with the current secret.
	newWrapped := relaytest.B64URL(bytes.Repeat([]byte{4}, relay.WrappedKeySize))
	req := e.signedChallengeFor(auth.ProofSecret, newKey)
	req["publicKey"], req["wrappedKey"] = newPub, newWrapped
	resp, body = e.Web("POST", "/api/secret", req)
	relaytest.Expect(t, resp, body, http.StatusForbidden) // not 401: the session is still good
	if !strings.Contains(body, "doesn't match") || !e.Status().SignedIn {
		t.Fatalf("a wrong current secret: %s", body)
	}
	e.Clock.Advance(auth.LoginRetryDelay)

	// Nor is a signature for signing in enough.
	req = e.signedChallengeFor(auth.ProofLogin, e.key)
	req["publicKey"], req["wrappedKey"] = newPub, newWrapped
	resp, body = e.Web("POST", "/api/secret", req)
	relaytest.Expect(t, resp, body, http.StatusForbidden)
	e.Clock.Advance(auth.LoginRetryDelay)

	req = e.signedChallengeFor(auth.ProofSecret, e.key)
	req["publicKey"], req["wrappedKey"] = newPub, newWrapped
	resp, body = e.Web("POST", "/api/secret", req)
	relaytest.Expect(t, resp, body, http.StatusNoContent)

	if !e.Status().SignedIn {
		t.Fatal("the browser that changed the secret was signed out")
	}
	resp, body = e.Request(otherBrowser, "GET", "/api/devices", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.Device(token, "GET", "/clip", nil)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.Web("GET", "/api/clip", nil)
	if strings.TrimSpace(body) != `{"clip":null}` {
		t.Fatalf("clip survived the secret change: %s", body)
	}
	resp, body = e.signIn(e.key)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	e.Clock.Advance(auth.LoginRetryDelay)
	resp, body = e.signIn(newKey)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if got := relaytest.Decode[map[string]string](t, body)["wrappedKey"]; got != newWrapped {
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
		{"192.168.1.10:8443", relaytest.CAPEM, relaytest.CASum},
		{"clips.example.com", relaytest.CAPEM, ""},
		{"192.168.1.10:8443", "", ""},
	} {
		e := newEnv(t, 1024, nil, func(_ *owner.Options, r *relay.Options) { r.CAPEM = []byte(c.pem) })
		e.setUp()
		resp, body := e.Web("GET", "/api/status", nil) // for its request's cookie: the jar has none for another Host
		relaytest.Expect(t, resp, body, http.StatusOK)
		resp, body = e.Request(e.Plain, "POST", "/api/devices", map[string]string{"name": "Phone", "wrappedKey": relaytest.SetupKey}, "Host", c.host, "Cookie", resp.Request.Header.Get("Cookie"))
		relaytest.Expect(t, resp, body, http.StatusCreated)
		if got := relaytest.Decode[struct{ CA string }](t, body).CA; got != c.want {
			t.Errorf("%s: ca = %q, want %q", c.host, got, c.want)
		}
	}
}

func TestHealthAndCA(t *testing.T) {
	e := newEnv(t, 1024, nil)
	resp, body := e.Request(e.Plain, "GET", "/healthz", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	resp, body = e.Request(e.Plain, "GET", "/ca.crt", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if body != relaytest.CAPEM || resp.Header.Get("Content-Type") != "application/x-x509-ca-cert" {
		t.Fatalf("ca.crt: %q %v", body, resp.Header)
	}
	resp, body = e.Request(e.Plain, "GET", "/api/nothing", nil)
	relaytest.Expect(t, resp, body, http.StatusNotFound)
	if resp.Header.Get("X-Frame-Options") != "DENY" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("security headers: %v", resp.Header)
	}
}

func TestWebUI(t *testing.T) {
	files := fstest.MapFS{
		"index.html":                {Data: []byte(`<html><app-root ngCspNonce="CCOPY_CSP_NONCE"></app-root><script src="main-ABCD1234.js"></script></html>`)},
		"main-ABCD1234.js":          {Data: []byte("console.log(1)")},
		"media/font-WXYZ0987.woff2": {Data: []byte("font")},
		"favicon.svg":               {Data: []byte("<svg/>")},
		".gitkeep":                  {Data: nil},
		"media/.hidden":             {Data: nil},
	}
	e := newEnv(t, 1024, webui.New(files, nil))

	var nonces []string
	for _, page := range []string{"/", "/login", "/setup", "/guide", "/join", "/app", "/signup", "/reset", "/account"} {
		resp, body := e.Request(e.Plain, "GET", page, nil)
		relaytest.Expect(t, resp, body, http.StatusOK)
		m := nonceInCSP.FindStringSubmatch(resp.Header.Get("Content-Security-Policy"))
		if m == nil || !strings.Contains(body, `ngCspNonce="`+m[1]+`"`) || strings.Contains(body, webui.NoncePlaceholder) {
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

	resp, body := e.Request(e.Plain, "GET", "/main-ABCD1234.js", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if resp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" || !strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("hashed asset headers: %v", resp.Header)
	}
	resp, body = e.Request(e.Plain, "GET", "/media/font-WXYZ0987.woff2", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	resp, body = e.Request(e.Plain, "GET", "/favicon.svg", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if resp.Header.Get("Cache-Control") != "public, max-age=3600" {
		t.Fatalf("unhashed asset headers: %v", resp.Header)
	}
	for _, p := range []string{"/index.html", "/.gitkeep", "/media/.hidden", "/media", "/media/", "/nope", "/login/extra", "/../etc/passwd"} {
		resp, body := e.Request(e.Plain, "GET", p, nil)
		relaytest.Expect(t, resp, body, http.StatusNotFound)
		if strings.Contains(body, "<html>") {
			t.Fatalf("%s: a program got a page", p)
		}
	}
	resp, body = e.Request(e.Plain, "POST", "/", "x")
	relaytest.Expect(t, resp, body, http.StatusMethodNotAllowed)
}

func TestWebUIMissing(t *testing.T) {
	e := newEnv(t, 1024, webui.New(fstest.MapFS{".gitkeep": {}}, nil))
	resp, body := e.Request(e.Plain, "GET", "/", nil)
	relaytest.Expect(t, resp, body, http.StatusServiceUnavailable)
	if !strings.Contains(body, "without its web UI") {
		t.Fatalf("body: %q", body)
	}
}
