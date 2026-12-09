// Package relaytest starts a relay for tests, with a kind of account
// plugged in, and talks to it the way the web app and the apps do: for the
// tests of each kind of account (internal/owner, and Cross Copy Paste
// Cloud's).
package relaytest

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"crosscopypaste/server/internal/relay"
	"crosscopypaste/server/internal/store"
)

// CAPEM stands for the server's own CA certificate, and CASum is its
// fingerprint.
const (
	CAPEM = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	CASum = "zPcjgKYqI1-_VHTCqF9vaNChOY8traGxnfN-ENSupyM"
)

// WrappedKey stands for the content key, wrapped by the browser; SetupKey
// for it as a setup code carries it. The server can't tell either from a
// real one.
var (
	WrappedKey = B64URL(bytes.Repeat([]byte{3}, relay.WrappedKeySize))
	SetupKey   = B64URL(bytes.Repeat([]byte{7}, relay.WrappedKeySize))
)

// Config is how to start a test server.
type Config struct {
	// Accounts makes the kind of account, with the database the server uses.
	Accounts func(db *store.DB) relay.Accounts
	// Parts are the schema's parts beside the server's own.
	Parts []store.Part
	// Tune changes the server's options before it starts.
	Tune func(*relay.Options)
}

// Env is a running test server, with a browser and a device to talk to it.
type Env struct {
	T       *testing.T
	Server  *relay.Server
	HTTP    *httptest.Server
	Browser *http.Client // keeps cookies, like a browser
	Plain   *http.Client // no cookies, like a device
	DB      *store.DB
	Clock   *Clock
	Logs    *Logs
}

// New starts a test server, with its clips waiting 10 minutes, its own CA
// (CAPEM), and the local addresses 192.168.1.10, localhost and 127.0.0.1.
func New(t *testing.T, c Config) *Env {
	t.Helper()
	e := &Env{T: t, Clock: NewClock(), Logs: &Logs{}}
	var err error
	e.DB, err = store.Open(filepath.Join(t.TempDir(), store.FileName), e.Clock.Now, c.Parts...)
	if err != nil {
		t.Fatal(err)
	}
	opts := relay.Options{
		Store:      e.DB,
		Accounts:   c.Accounts(e.DB),
		TTL:        10 * time.Minute,
		CAPEM:      []byte(CAPEM),
		LocalHosts: []string{"192.168.1.10", "localhost", "127.0.0.1"},
		Version:    "test",
		Logf:       e.Logs.Logf,
		Now:        e.Clock.Now,
	}
	if c.Tune != nil {
		c.Tune(&opts)
	}
	e.Server, err = relay.New(opts)
	if err != nil {
		e.DB.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Server.Close() })
	e.HTTP = httptest.NewTLSServer(e.Server.Handler())
	t.Cleanup(e.HTTP.Close)
	e.Plain = e.HTTP.Client()
	jar, _ := cookiejar.New(nil)
	e.Browser = &http.Client{Transport: e.Plain.Transport, Jar: jar}
	return e
}

// Request sends body (a string as is, anything else as JSON); headers
// alternate name and value ("Host" sets the request's Host).
func (e *Env) Request(c *http.Client, method, path string, body any, headers ...string) (*http.Response, string) {
	e.T.Helper()
	var r io.Reader
	contentType := ""
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		j, err := json.Marshal(b)
		if err != nil {
			e.T.Fatal(err)
		}
		r, contentType = bytes.NewReader(j), "application/json"
	}
	req, err := http.NewRequest(method, e.HTTP.URL+path, r)
	if err != nil {
		e.T.Fatal(err)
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
		e.T.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

// Web sends a request from the browser.
func (e *Env) Web(method, path string, body any, headers ...string) (*http.Response, string) {
	e.T.Helper()
	return e.Request(e.Browser, method, path, body, headers...)
}

// Device sends a request from a device with its token.
func (e *Env) Device(token, method, path string, body any, headers ...string) (*http.Response, string) {
	e.T.Helper()
	return e.Request(e.Plain, method, path, body, append([]string{"Authorization", "Bearer " + token}, headers...)...)
}

// AddDeviceCode adds a device in the web app (signed in) and returns its
// setup token: what its setup code carries.
func (e *Env) AddDeviceCode(name string) (id, setupToken string) {
	e.T.Helper()
	resp, body := e.Web("POST", "/api/devices", map[string]string{"name": name, "wrappedKey": SetupKey})
	Expect(e.T, resp, body, http.StatusCreated)
	out := Decode[struct {
		Device relay.DeviceJSON `json:"device"`
		Token  string           `json:"token"`
	}](e.T, body)
	return out.Device.ID, out.Token
}

// AddDevice adds a device and claims its own token, as an app does.
func (e *Env) AddDevice(name string) (id, token string) {
	e.T.Helper()
	id, setup := e.AddDeviceCode(name)
	resp, body := e.Device(setup, "POST", "/device/claim", Claim("app"))
	Expect(e.T, resp, body, http.StatusOK)
	return id, Decode[map[string]string](e.T, body)["token"]
}

// Claim is the body an app claims a setup code with: the same app always
// sends the same value.
func Claim(app string) map[string]string {
	sum := sha256.Sum256([]byte("claim " + app))
	return map[string]string{"claim": B64URL(sum[:])}
}

// Status is what GET /api/status answers.
type Status struct {
	Mode     string        `json:"mode"`
	SetUp    bool          `json:"setUp"`
	SignedIn bool          `json:"signedIn"`
	Version  string        `json:"version"`
	Plan     string        `json:"plan"`
	Email    string        `json:"email"`
	Limits   *relay.Limits `json:"limits"`
	Premium  *relay.Limits `json:"premium"`
	Price    string        `json:"price"`
}

// Status asks GET /api/status, in the browser.
func (e *Env) Status() Status {
	e.T.Helper()
	resp, body := e.Web("GET", "/api/status", nil)
	Expect(e.T, resp, body, http.StatusOK)
	return Decode[Status](e.T, body)
}

// DeviceSelf is what GET /device and PATCH /device answer.
type DeviceSelf struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Via     string        `json:"via"`
	Plan    string        `json:"plan"`
	Limits  relay.Limits  `json:"limits"`
	Email   string        `json:"email"`
	Premium *relay.Limits `json:"premium"`
	Count   int           `json:"deviceCount"`
}

// Expect fails the test unless resp has the status want.
func Expect(t *testing.T, resp *http.Response, body string, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d (%s)", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, want, body)
	}
}

// Decode reads a JSON body, or fails the test.
func Decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("bad JSON %q: %v", body, err)
	}
	return v
}

// B64URL is b as unpadded base64url, as the API takes bytes.
func B64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// ClipBody is an encrypted clip as a device sends it: data stands for the
// ciphertext.
func ClipBody(data string, chars int) map[string]any {
	return map[string]any{"iv": B64URL(bytes.Repeat([]byte{7}, 12)), "data": B64URL([]byte(data)), "chars": chars}
}

// Clock is a test's clock: it moves only when told.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock starts at noon on 1 January 2026.
func NewClock() *Clock { return &Clock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)} }

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// Logs keeps what the server logs. Safe from any goroutine.
type Logs struct {
	mu    sync.Mutex
	lines []string
}

func (l *Logs) Logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, sprintf(format, args...))
}

// All is every line logged so far.
func (l *Logs) All() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

func (l *Logs) String() string { return strings.Join(l.All(), "\n") }

var setupCodeLine = regexp.MustCompile(`Setup code: ([0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4})`)

// LastSetupCode is the setup code the server printed last, or fails the test.
func (l *Logs) LastSetupCode(t *testing.T) string {
	t.Helper()
	all := l.All()
	for i := len(all) - 1; i >= 0; i-- {
		if m := setupCodeLine.FindStringSubmatch(all[i]); m != nil {
			return m[1]
		}
	}
	t.Fatalf("no setup code in the log:\n%s", l)
	return ""
}

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

// Problems are the problem lines logged so far.
func (e *Env) Problems() []string {
	var out []string
	for _, l := range e.Logs.All() {
		if strings.HasPrefix(l, "problem ") {
			out = append(out, l)
		}
	}
	return out
}

// HasProblem fails the test unless a problem line starting with want was
// logged.
func (e *Env) HasProblem(want string) {
	e.T.Helper()
	for _, l := range e.Problems() {
		if strings.HasPrefix(l, want) {
			return
		}
	}
	e.T.Fatalf("no line %q in:\n%s", want, strings.Join(e.Problems(), "\n"))
}
