package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"
)

// maxClip is the largest answer we read: a clip as large as the server allows.
const maxClip = 32 << 20

// errRemoved: the server doesn't know this device's token (revoked, or the
// secret was changed).
var errRemoved = errors.New("this device was removed in the web UI, or the secret was changed. Set it up again: ccopy setup")

// errSignedOut is errRemoved on the Cloud.
var errSignedOut = errors.New("this computer was signed out: removed in the web app, or the password was reset. Sign in again: ccopy logout, then ccopy login")

// errTooOld is the server saying this version is older than it accepts.
type errTooOld struct{ min string }

func (e errTooOld) Error() string {
	if e.min == "" {
		return "this version of ccopy is too old for the server. Update it: ccopy update"
	}
	return "this version of ccopy is too old for the server, which needs " + e.min + " or newer. Update it: ccopy update"
}

// errUntrusted: TLS failed because the server uses its own certificate.
type errUntrusted struct{ host string }

func (e errUntrusted) Error() string {
	return e.host + "'s certificate isn't trusted. Directly on your network, the server uses its own: set this machine up with a code made at that address (ccopy setup), or use your tunnel's"
}

type client struct {
	base  string // https://host[:port]
	host  string
	token string // none for signing in
	key   []byte
	name  string // this device's, for the clips it sends
	cloud bool   // Cross Copy Paste Cloud: signing in again is ccopy login
	http  *http.Client
	// offlineMark is a file that says the server couldn't be reached: the
	// next request that gets through reports it, and removes the file.
	offlineMark string
}

type clip struct {
	IV        string  `json:"iv"`
	Data      string  `json:"data"`
	ExpiresIn float64 `json:"expiresIn"`
}

// maxAge is how far a clip's time may be from this machine's: clips wait a day
// at most, on the Cloud or a server of your own. The rest is for clocks that
// are off.
const maxAge = 25 * time.Hour

func (c *client) open(k *clip) (opened, error) {
	o, err := open(k.IV, k.Data, c.key, time.Now(), maxAge)
	if c.cloud && errors.Is(err, errDecrypt) {
		err = errDecryptCloud
	}
	return o, err
}

type device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// The account's, on the Cloud.
	Email string `json:"email"`
	// Whether the account's apps send problem reports.
	Reports bool `json:"reports"`
}

// newClient trusts the system's certificates and, if caPEM is given, the
// server's own CA as well.
func newClient(base, token string, key, caPEM []byte) (*client, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if len(caPEM) > 0 && !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("the server certificate file isn't a PEM certificate")
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("%q isn't a server address like https://clips.example.com", base)
	}
	return &client{
		base:  strings.TrimRight(base, "/"),
		host:  u.Host,
		token: token,
		key:   key,
		http: &http.Client{
			// Every request is small and answered at once: 8 seconds to
			// connect, 15 in all (30 to send or receive a clip: call), then
			// the server counts as out of reach.
			Timeout: clipTimeout,
			Transport: &http.Transport{
				Proxy:               http.ProxyFromEnvironment,
				DialContext:         (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
				TLSClientConfig:     &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
				TLSHandshakeTimeout: 8 * time.Second,
			},
			// Never follow a redirect anywhere with the token.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// appName is how this program is named to the server, whatever the system
// it runs on: the device list says "Command line", and the server knows how
// old a version it accepts (docs/protocol.md, Apps too old for the server).
func appName() string { return "cli" }

// newestApps is GET /api/status's "apps": the newest version of each app the
// server knows of (docs/protocol.md, Update notices). Nil when it says none,
// or doesn't answer within a moment: it's only for a hint, so a server that
// can't be reached isn't marked or reported here.
func (c *client) newestApps() map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/status", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("X-Ccopy-App", appName()+"/"+version)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ccopy/"+version)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var status struct {
		Apps map[string]string `json:"apps"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&status) != nil {
		return nil
	}
	return status.Apps
}

// checkIn tells the server this machine now has ccopy version v, just
// installed, for the web UI's device list: the next command would, but that may
// be days away. Only a courtesy, so it's quick, and nothing is said or marked
// if it fails.
func (c *client) checkIn(v string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/device", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Ccopy-App", appName()+"/"+v)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ccopy/"+v)
	if resp, err := c.http.Do(req); err == nil {
		resp.Body.Close()
	}
}

// do sends a request and returns the answer, whatever its status.
func (c *client) do(method, path string, body any) (*http.Response, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		rd = bytes.NewReader(b)
	}
	limit := requestTimeout
	if strings.HasPrefix(path, "/clip") {
		limit = clipTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("X-Ccopy-App", appName()+"/"+version)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ccopy/"+version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if unreachable(err) {
			c.markOffline()
		}
		return nil, nil, c.describe(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxClip+1))
	if err != nil {
		return nil, nil, c.describe(err)
	}
	if len(data) > maxClip {
		return nil, nil, errors.New("the server's answer is larger than ccopy accepts")
	}
	c.backOnline()
	return resp, data, nil
}

// unreachable reports whether a request failed because the server couldn't
// be reached (no network, no answer), rather than, say, its certificate.
func unreachable(err error) bool {
	var unknown x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalid x509.CertificateInvalidError
	var tlsErr *tls.CertificateVerificationError
	if errors.As(err, &unknown) || errors.As(err, &hostErr) || errors.As(err, &invalid) || errors.As(err, &tlsErr) {
		return false
	}
	var dns *net.DNSError
	var op *net.OpError
	var netErr net.Error
	return errors.As(err, &dns) || errors.As(err, &op) || (errors.As(err, &netErr) && netErr.Timeout())
}

// How long a request may take in all, and one that sends or receives a
// clip: then the server counts as out of reach.
const (
	requestTimeout = 15 * time.Second
	clipTimeout    = 30 * time.Second
)

// outageTries is how many requests in a row must have failed to report
// it: one alone is a blip.
const outageTries = 2

// offlineSpell is what the offline mark holds: the first and last request
// that couldn't reach the server, and how many couldn't.
type offlineSpell struct {
	First, Last time.Time
	Count       int
}

// readSpell reads the offline mark; ok is false if there's none. A mark that
// can't be read (an older one, or damaged) is a spell with nothing known.
func readSpell(path string) (s offlineSpell, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return offlineSpell{}, false
	}
	if json.Unmarshal(b, &s) != nil {
		return offlineSpell{}, true
	}
	return s, true
}

// markOffline notes that the server couldn't be reached.
func (c *client) markOffline() {
	if c.offlineMark == "" || c.token == "" {
		return
	}
	now := time.Now().UTC()
	s, _ := readSpell(c.offlineMark)
	if s.Count == 0 {
		s = offlineSpell{First: now}
	}
	s.Last, s.Count = now, s.Count+1
	b, _ := json.Marshal(s)
	os.WriteFile(c.offlineMark, append(b, '\n'), 0o600)
}

// backOnline ends a spell without the server now that it can be reached,
// and reports it if it was an outage.
func (c *client) backOnline() {
	if c.offlineMark == "" {
		return
	}
	s, ok := readSpell(c.offlineMark)
	if !ok || os.Remove(c.offlineMark) != nil {
		return
	}
	if s.Count >= outageTries {
		c.report("offline")
	}
}

// report tells the server what kind of problem happened here (never what
// was copied), if the account allows problem reports. Best effort.
func (c *client) report(kind string) {
	if c.token == "" {
		return
	}
	if d, err := c.device(); err == nil && d.Reports {
		c.call(http.MethodPost, "/device/report", map[string]string{"kind": kind, "os": osName()})
	}
}

// osName is this system, for problem reports: "macOS", or the Linux
// distribution's name, like "Ubuntu 26.04 LTS".
func osName() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "linux":
		if b, err := os.ReadFile("/etc/os-release"); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
					if v = strings.Trim(v, `"'`); v != "" && len(v) <= 60 {
						return v
					}
				}
			}
		}
		return "Linux"
	}
	return runtime.GOOS
}

// call sends a request and returns the body of a 2xx answer (nil for 204).
func (c *client) call(method, path string, body any) ([]byte, error) {
	resp, data, err := c.do(method, path, body)
	switch {
	case err != nil:
		return nil, err
	case resp.StatusCode == http.StatusNoContent:
		return nil, nil
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return data, nil
	}
	return nil, c.failure(resp, data)
}

// callJSON is call, decoding the answer into out.
func (c *client) callJSON(method, path string, body, out any) error {
	data, err := c.call(method, path, body)
	if err == nil && out != nil {
		if json.Unmarshal(data, out) != nil {
			err = fmt.Errorf("%s's answer wasn't what ccopy expected. Is ccopy up to date? ccopy update", c.host)
		}
	}
	return err
}

// failure is the error for an answer that isn't 2xx.
func (c *client) failure(resp *http.Response, data []byte) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		if c.cloud {
			return errSignedOut
		}
		return errRemoved
	case http.StatusUpgradeRequired:
		var e struct {
			Min string `json:"min"`
		}
		json.Unmarshal(data, &e)
		return errTooOld{printable(e.Min)}
	case http.StatusRequestEntityTooLarge:
		// The clip is over the limit the server sends; in words, as every app
		// says it (docs/protocol.md, Plans and limits).
		var e struct {
			Limit int64 `json:"limit"`
		}
		if json.Unmarshal(data, &e) == nil && e.Limit > 0 {
			if c.cloud {
				return fmt.Errorf("this clip is too long for your plan, which takes clips of up to %s", clipWords(e.Limit))
			}
			return fmt.Errorf("this clip is too long for your server, which takes clips of up to %s", clipWords(e.Limit))
		}
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && printable(e.Error) != "" {
		return errors.New(printable(e.Error))
	}
	return fmt.Errorf("%s answered with HTTP %d", c.host, resp.StatusCode)
}

func (c *client) describe(err error) error {
	var unknown x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalid x509.CertificateInvalidError
	var dns *net.DNSError
	var tlsErr *tls.CertificateVerificationError
	switch {
	case errors.As(err, &unknown):
		return errUntrusted{c.host}
	case errors.As(err, &hostErr):
		return fmt.Errorf("the server's certificate doesn't cover %s. Add it to CCOPY_HOSTS on the server and restart it", c.host)
	case errors.As(err, &invalid):
		return fmt.Errorf("%s's certificate isn't valid: %s", c.host, printable(invalid.Error()))
	case errors.As(err, &tlsErr):
		return errUntrusted{c.host}
	case errors.As(err, &dns):
		return fmt.Errorf("can't find %s. Check this machine's internet connection", c.host)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%s didn't answer in time", c.host)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return fmt.Errorf("can't reach %s: %v", c.host, err)
}

func (c *client) device() (device, error) {
	var d device
	data, err := c.call(http.MethodGet, "/device", nil)
	if err == nil {
		err = json.Unmarshal(data, &d)
	}
	return d, err
}

func (c *client) rename(name string) (device, error) {
	var d device
	data, err := c.call(http.MethodPatch, "/device", map[string]string{"name": name})
	if err == nil {
		err = json.Unmarshal(data, &d)
	}
	return d, err
}

func (c *client) send(text string) (sealed, error) {
	s, err := seal(text, c.key, clipHeader{At: time.Now().UnixMilli(), From: cleanName(c.name), App: appName() + "/" + version})
	if err != nil {
		return s, err
	}
	_, err = c.call(http.MethodPut, "/clip", s)
	return s, err
}

// claim swaps the setup code's token (c.token) for the device's own, and the
// content key, wrapped with the setup code's secret. claimKey makes the value
// that says it's this machine claiming (claimValue): the same each time, so
// claiming again works, but not for somebody else who copied the code.
func (c *client) claim(claimKey []byte) (d device, token, wrapped string, err error) {
	var out struct {
		device
		Token      string `json:"token"`
		WrappedKey string `json:"wrappedKey"`
	}
	data, err := c.call(http.MethodPost, "/device/claim", map[string]string{"claim": claimValue(claimKey, c.token)})
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	if err == nil && out.Token == "" {
		err = errors.New("the server didn't give this device a token")
	}
	return out.device, out.Token, out.WrappedKey, err
}

// peek returns the waiting clip still encrypted (without counting it as
// received), or nil if none is waiting.
func (c *client) peek() (*clip, error) { return c.getClip("/clip?peek=1") }

func (c *client) getClip(path string) (*clip, error) {
	data, err := c.call(http.MethodGet, path, nil)
	if err != nil || data == nil {
		return nil, err
	}
	var k clip
	if err := json.Unmarshal(data, &k); err != nil {
		return nil, errors.New("the server's answer wasn't a clip")
	}
	return &k, nil
}

// receive returns the waiting clip, or false if none is waiting.
func (c *client) receive() (opened, bool, error) {
	k, err := c.getClip("/clip")
	if err != nil || k == nil {
		return opened{}, false, err
	}
	o, err := c.open(k)
	return o, true, err
}

// leave removes this device from its account, best effort.
func (c *client) leave() {
	c.call(http.MethodDelete, "/device", nil) //nolint:errcheck // the owner sees it, and can remove it
}

func (c *client) clear() error {
	_, err := c.call(http.MethodDelete, "/clip", nil)
	return err
}

// fetchCA downloads the server's CA certificate *without* verifying TLS: we
// don't trust anything yet. The caller checks it against the setup code's
// fingerprint before trusting it.
func fetchCA(base string) ([]byte, error) {
	hc := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			DialContext:     (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // checked by its fingerprint
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := hc.Get(strings.TrimRight(base, "/") + "/ca.crt")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server didn't offer its certificate (HTTP %d)", resp.StatusCode)
	}
	pemBytes, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	block, err := certBlock(pemBytes)
	if err != nil {
		return nil, err
	}
	// Only the certificate that gets checked, not others that may follow it.
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes}), nil
}

func certBlock(pemBytes []byte) (*pem.Block, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("that isn't a PEM certificate")
	}
	return block, nil
}

// certSum is the certificate's SHA-256, as in a setup code.
func certSum(pemBytes []byte) ([]byte, error) {
	block, err := certBlock(pemBytes)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(block.Bytes)
	return sum[:], nil
}
