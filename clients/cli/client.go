package main

import (
	"bytes"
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

// errUnknownRequest: the server is older than this ccopy.
type errUnknownRequest struct {
	host   string
	status int
}

func (e errUnknownRequest) Error() string {
	return fmt.Sprintf("%s doesn't know this request (HTTP %d). Is the server up to date?", e.host, e.status)
}

// errUntrusted: TLS failed because the server uses its own certificate.
type errUntrusted struct{ host string }

func (e errUntrusted) Error() string {
	return e.host + "'s certificate isn't trusted. Directly on your network, the server uses its own: run `ccopy setup` to trust it, or use your tunnel's address"
}

type client struct {
	base  string // https://host[:port]
	host  string
	token string // none for signing in
	key   []byte
	cloud bool // Cross Copy Paste Cloud: signing in again is ccopy login
	http  *http.Client
}

type clip struct {
	IV        string  `json:"iv"`
	Data      string  `json:"data"`
	Chars     int     `json:"chars"`
	From      string  `json:"from"`
	FromApp   string  `json:"fromApp"`
	Age       float64 `json:"age"`
	ExpiresIn float64 `json:"expiresIn"`
}

type device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// The account's, on the Cloud.
	Email string `json:"email"`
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
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				Proxy:               http.ProxyFromEnvironment,
				TLSClientConfig:     &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
				TLSHandshakeTimeout: 10 * time.Second,
			},
			// Never follow a redirect anywhere with the token.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// call sends a request and returns the body of a 2xx answer (nil for 204).
// appName is how this program is named to the server: the device list says
// "Linux app" or "Mac app".
func appName() string {
	switch runtime.GOOS {
	case "linux":
		return "linux"
	case "darwin":
		return "macos"
	}
	return "ccopy"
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
	req, err := http.NewRequest(method, c.base+path, rd)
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
	return resp, data, nil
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
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return errUnknownRequest{c.host, resp.StatusCode}
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		return errors.New(e.Error)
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
		return fmt.Errorf("%s's certificate isn't valid: %v", c.host, invalid)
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
	s, err := seal(text, c.key)
	if err != nil {
		return s, err
	}
	_, err = c.call(http.MethodPut, "/clip", s)
	return s, err
}

// claim swaps the setup code's token (c.token) for the device's own.
func (c *client) claim() (device, string, error) {
	var out struct {
		device
		Token string `json:"token"`
	}
	data, err := c.call(http.MethodPost, "/device/claim", nil)
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	if err == nil && out.Token == "" {
		err = errors.New("the server didn't give this device a token. Is the server up to date?")
	}
	return out.device, out.Token, err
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
		return nil, errors.New("the server's answer wasn't a clip. Is the server up to date?")
	}
	return &k, nil
}

// receive returns the waiting clip's text, or a nil clip if none is waiting.
func (c *client) receive() (text string, k *clip, err error) {
	k, err = c.getClip("/clip")
	if err != nil || k == nil {
		return "", nil, err
	}
	text, err = open(k.IV, k.Data, c.key)
	return text, k, err
}

func (c *client) clear() error {
	_, err := c.call(http.MethodDelete, "/clip", nil)
	return err
}

// fetchCA downloads the server's CA certificate *without* verifying TLS: we
// don't trust anything yet. The caller checks its fingerprint (the setup
// code's, or the person does) before trusting it.
func fetchCA(base string) ([]byte, error) {
	hc := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // checked by the person, by fingerprint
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

// fingerprint is the certificate's SHA-256, as the server logs it: "4B:29:DF:…".
func fingerprint(pemBytes []byte) (string, error) {
	sum, err := certSum(pemBytes)
	if err != nil {
		return "", err
	}
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":"), nil
}
