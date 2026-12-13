package main

// Cross Copy Paste Cloud from a terminal: `ccopy login`, `ccopy logout` and
// `ccopy signup` (docs/protocol.md, "Signing in"). The password makes the unlock
// key here, with Argon2id; the server only sees a signature, and gives back
// the content key wrapped, which only that unlock key opens.

import (
	"bufio"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"
)

const (
	cloudHost    = "crosscopypaste.com"
	cloudAddress = "https://" + cloudHost
)

// cloudURL is Cross Copy Paste Cloud. CCOPY_CLOUD_URL points ccopy at another
// one, for testing.
func cloudURL() string {
	if u := os.Getenv("CCOPY_CLOUD_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return cloudAddress
}

// kdfParams is an account's password hashing, from /api/login/start.
type kdfParams struct {
	Type string `json:"type"`
	Salt string `json:"salt"`
	M    uint32 `json:"m"`
	T    uint32 `json:"t"`
	P    uint32 `json:"p"`
}

var errUnsafeKDF = errors.New("the server asked for weaker (or far slower) password hashing than Cross Copy Paste uses, so ccopy stopped")

// unlockKey is Argon2id of the password (in Unicode NFC, so any keyboard
// gives the same key). Parameters outside the protocol's bounds are refused,
// so a server can't weaken the key or stall this machine.
func unlockKey(password string, k kdfParams) ([]byte, error) {
	if k.Type != "argon2id" {
		return nil, fmt.Errorf("the server signs in with %q, which this ccopy doesn't know. Update it: ccopy update", k.Type)
	}
	salt, err := unb64(k.Salt)
	if err != nil || len(salt) < 16 || len(salt) > 64 ||
		k.M < 65536 || k.M > 262144 || k.T < 3 || k.T > 4 || k.P < 4 || k.P > 16 {
		return nil, errUnsafeKDF
	}
	return argon2.IDKey([]byte(norm.NFC.String(password)), salt, k.T, k.M, uint8(k.P), 32), nil
}

const (
	hkdfSalt    = "CrossCopyPaste"
	loginPrefix = "ccopy v2 login:" // what a signature that signs in starts with
)

var wrapAAD = []byte("ccopy v2 wrap")

// signInKeys derives the sign-in key (Ed25519) and the wrap key (AES-256-GCM)
// from the unlock key.
func signInKeys(unlock []byte) (ed25519.PrivateKey, []byte, error) {
	seed, err := hkdf.Key(sha256.New, unlock, []byte(hkdfSalt), "ccopy v2 login", 32)
	if err != nil {
		return nil, nil, err
	}
	wrap, err := hkdf.Key(sha256.New, unlock, []byte(hkdfSalt), "ccopy v2 wrap", 32)
	if err != nil {
		return nil, nil, err
	}
	return ed25519.NewKeyFromSeed(seed), wrap, nil
}

var errWrongKey = errors.New("your password didn't open the key to your clips. If you reset your password just now, try again")

// unwrapKey opens the wrapped content key: a 12-byte IV, then the key sealed
// with AES-256-GCM.
func unwrapKey(wrapKey []byte, wrapped string) ([]byte, error) {
	w, err := unb64(wrapped)
	if err != nil || len(w) != 12+keyBytes+16 {
		return nil, errors.New("the server's wrapped key isn't one")
	}
	aead, err := gcm(wrapKey)
	if err != nil {
		return nil, err
	}
	key, err := aead.Open(nil, w[:12], w[12:], wrapAAD)
	if err != nil {
		return nil, errWrongKey
	}
	return key, nil
}

// setupKey opens the content key with a setup code's secret.
func setupKey(secret []byte, wrapped string) ([]byte, error) {
	wrap, err := hkdf.Key(sha256.New, secret, []byte(hkdfSalt), "ccopy v2 setup", 32)
	if err != nil {
		return nil, err
	}
	key, err := unwrapKey(wrap, wrapped)
	if errors.Is(err, errWrongKey) {
		err = errors.New("the setup code didn't open the key to your clips. Add the device again in the web UI")
	}
	return key, err
}

// cloudSelf is what GET /device says about this device and its account.
type cloudSelf struct {
	Name   string `json:"name"`
	Plan   string `json:"plan"`
	Email  string `json:"email"`
	Count  int    `json:"deviceCount"`
	Limits struct {
		ClipBytes int64 `json:"clipBytes"`
		Devices   int   `json:"devices"`
	} `json:"limits"`
}

// login signs this computer in to the Cloud as a new device:
// `ccopy login [email]`. The email and password are asked for (the password
// hidden), or read from stdin, a line each, when it's piped.
func (a *app) login(args []string) error {
	var email string
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			return fmt.Errorf("unknown option %s. Usage: ccopy login [email]", arg)
		}
		email = arg
	}
	// A server of your own this computer is set up with: left once the
	// Cloud's sign-in has worked.
	var leaving *config
	if cfg, err := loadConfig(a.config); err == nil {
		own, err := a.replacing(cfg)
		if err != nil {
			return err
		}
		if own {
			leaving = &cfg
		}
	}
	base := cloudURL()
	c, err := newClient(base, "", nil, nil)
	if err != nil {
		return err
	}
	c.cloud = true
	if a.stdinTTY {
		fmt.Fprintln(a.stderr, "Cross Copy Paste Cloud. (For your own server: ccopy setup)")
	}
	if email == "" {
		if email, err = a.ask("Email: ", false); err != nil {
			return errors.New("no email address given")
		}
	}
	password, err := a.ask("Password: ", true)
	if err != nil || password == "" {
		return errors.New("no password given")
	}

	var start struct {
		Challenge string    `json:"challenge"`
		KDF       kdfParams `json:"kdf"`
	}
	if err := c.callJSON(http.MethodPost, "/api/login/start", map[string]string{"email": email}, &start); err != nil {
		return err
	}
	unlock, err := unlockKey(password, start.KDF)
	if err != nil {
		return err
	}
	signKey, wrapKey, err := signInKeys(unlock)
	if err != nil {
		return err
	}
	resp, data, err := c.do(http.MethodPost, "/api/login", map[string]any{
		"challenge": start.Challenge,
		"signature": b64(ed25519.Sign(signKey, []byte(loginPrefix+start.Challenge))),
		"device":    map[string]string{"name": deviceName()},
	})
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusCreated:
	case http.StatusUnauthorized:
		return errors.New("wrong email or password")
	case http.StatusForbidden:
		return planFull(data, base)
	default:
		return c.failure(resp, data)
	}
	var me struct {
		Name       string `json:"name"`
		Token      string `json:"token"`
		WrappedKey string `json:"wrappedKey"`
	}
	if err := json.Unmarshal(data, &me); err != nil || me.Token == "" {
		return errors.New("the server's answer wasn't a sign-in")
	}
	key, err := unwrapKey(wrapKey, me.WrappedKey)
	if err != nil {
		// Don't leave a device behind that can't read anything.
		c.token = me.Token
		c.leave()
		return err
	}
	c.token = me.Token
	cfg := config{URL: base, Token: me.Token, Key: b64(key), Name: me.Name}
	if err := cfg.save(a.config); err != nil {
		// Nor one whose token nobody has: it takes a place on the plan.
		c.leave()
		return fmt.Errorf("couldn't save %s: %v", a.config, err)
	}
	if leaving != nil {
		host := a.leaveOld(*leaving)
		defer fmt.Fprintf(a.stdout, "This computer left %s.\n", host)
	}

	var self cloudSelf
	if err := c.callJSON(http.MethodGet, "/device", nil, &self); err != nil || printable(self.Email) == "" {
		fmt.Fprintf(a.stdout, "Signed in. This computer is “%s”.\n", printable(me.Name))
		return nil
	}
	fmt.Fprintf(a.stdout, "Signed in as %s. This computer is “%s”.\n%s\n", printable(self.Email), printable(self.Name), describePlan(self))
	return nil
}

// describePlan: "Free plan: 2 of 3 devices, clips up to about 2,500 words."
func describePlan(s cloudSelf) string {
	plan := "Free plan"
	if s.Plan == "premium" {
		plan = "Premium"
	}
	devices := fmt.Sprintf("%d devices", s.Count)
	if s.Limits.Devices > 0 {
		devices = fmt.Sprintf("%d of %d devices", s.Count, s.Limits.Devices)
	}
	return fmt.Sprintf("%s: %s, clips up to %s.", plan, devices, clipWords(s.Limits.ClipBytes))
}

// planFull explains a 403 from signing in: every place on the plan is taken.
func planFull(data []byte, base string) error {
	var full struct {
		Error string `json:"error"`
		Plan  string `json:"plan"`
		Limit int    `json:"limit"`
	}
	if json.Unmarshal(data, &full) != nil || full.Limit == 0 {
		return errors.New("the server refused this sign-in (HTTP 403)")
	}
	switch full.Plan {
	case "free":
		return fmt.Errorf("your free plan has room for %d devices, and they’re all in use.\nRemove one at %s/app, or go Premium", full.Limit, base)
	case "premium":
		return fmt.Errorf("your Premium plan has room for %d devices, and they’re all in use.\nRemove one at %s/app", full.Limit, base)
	}
	return errors.New(printable(full.Error))
}

// deviceName is this computer's name, as the device list shows it: its host
// name without the domain.
func deviceName() string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	if h == "" || h == "localhost" {
		if runtime.GOOS == "darwin" {
			return "Mac"
		}
		return "Linux computer"
	}
	return cutName(h) // a long host name would be cut by the server anyway
}

// replacing, for ccopy login on a computer that's set up already: it says
// where, and asks. On the Cloud, yes logs out first, which frees this
// computer's place on the plan. On a server of your own, yes goes on to the
// sign-in, and that server is left only once it has worked (leaveOld), so a
// mistyped password changes nothing: own is true then. Only a person is
// asked: piped, it stops, saying what to do.
func (a *app) replacing(cfg config) (own bool, err error) {
	if !a.stdinTTY {
		return false, fmt.Errorf("this computer is already set up, on %s. To sign in again, first: ccopy logout (or, if that server is gone, use a setup code from the Cloud's Add device: ccopy setup)", strings.TrimPrefix(cfg.URL, "https://"))
	}
	fmt.Fprintf(a.stderr, "This computer is %s.\n", a.where(cfg))
	own = !cfg.onCloud()
	question := "Log out first? (yes/no) "
	if own {
		question = "Sign in to Cross Copy Paste Cloud instead? Your server is left once you're signed in. (yes/no) "
	}
	answer, _ := a.ask(question, false)
	if yes := strings.ToLower(answer); yes != "y" && yes != "yes" {
		return false, errors.New("nothing changed")
	}
	if own {
		return true, nil
	}
	return false, a.logout()
}

// leaveOld, once this computer is signed in to the Cloud: tells the server of
// your own it was set up with that it's gone (best effort, as the apps do),
// and forgets that server's certificate. It says which server that was.
func (a *app) leaveOld(old config) string {
	if c, err := old.client(); err == nil {
		c.leave()
	}
	if old.CA != "" && filepath.Dir(old.CA) == filepath.Dir(a.config) {
		os.Remove(old.CA)
	}
	return strings.TrimPrefix(old.URL, "https://")
}

// where: "signed in to Cross Copy Paste Cloud as ana@example.com", or "set
// up on your own server, ccp.example.com".
func (a *app) where(cfg config) string {
	if !cfg.onCloud() {
		return "set up on your own server, " + strings.TrimPrefix(cfg.URL, "https://")
	}
	var self cloudSelf
	if c, err := cfg.client(); err == nil && c.callJSON(http.MethodGet, "/device", nil, &self) == nil && printable(self.Email) != "" {
		return "signed in to Cross Copy Paste Cloud as " + printable(self.Email)
	}
	return "signed in to Cross Copy Paste Cloud"
}

// logout removes this computer from its devices (on the Cloud, that frees its
// place on the plan) and forgets its settings.
func (a *app) logout() error {
	cfg, err := loadConfig(a.config)
	if err != nil {
		return errors.New("this computer isn't signed in")
	}
	c, err := cfg.client()
	if err != nil {
		return err
	}
	_, err = c.call(http.MethodDelete, "/device", nil)
	var tooOld errTooOld
	switch {
	case errors.As(err, &tooOld):
		return err // it says how to update
	case err != nil && !errors.Is(err, errRemoved) && !errors.Is(err, errSignedOut):
		return fmt.Errorf("%v. Nothing changed: try again later. If that server is gone for good, set this machine up with a new setup code instead: ccopy setup", err)
	}
	if err := a.forget(cfg); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, "Signed out, and removed this computer from your devices.")
	return nil
}

// forget deletes the settings, and the server's own certificate if ccopy kept one.
func (a *app) forget(cfg config) error {
	if cfg.CA != "" && filepath.Dir(cfg.CA) == filepath.Dir(a.config) {
		os.Remove(cfg.CA)
	}
	if err := os.Remove(a.config); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// signup opens the Cloud's sign-up page: accounts are made there (or in the
// apps), then `ccopy login` signs this computer in.
func (a *app) signup() error {
	u := cloudURL() + "/signup"
	if openBrowser(u) == nil {
		fmt.Fprintf(a.stdout, "Opening %s in your browser…\nThen sign in here: ccopy login\n", u)
		return nil
	}
	fmt.Fprintf(a.stdout, "Create your account at %s\nThen sign in here: ccopy login\n", u)
	return nil
}

// openBrowser opens a link in the desktop's browser, if there's a desktop.
func openBrowser(u string) error {
	var cmd *exec.Cmd
	switch {
	case runtime.GOOS == "darwin":
		cmd = exec.Command("open", u)
	case os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "":
		cmd = exec.Command("xdg-open", u)
	default:
		return errors.New("no desktop")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() //nolint:errcheck // the browser carries on without us
	return nil
}

// ask reads a line: typed (hidden for a password), or piped in. A password is
// taken as typed, spaces and all, as the other apps take it; only the line
// ending goes. Other answers, like the email address, are trimmed.
func (a *app) ask(prompt string, hidden bool) (string, error) {
	trim := strings.TrimSpace
	if hidden {
		trim = func(s string) string { return strings.TrimRight(s, "\r\n") }
	}
	if !a.stdinTTY {
		// One reader for every line: each would otherwise buffer the rest.
		if a.lines == nil {
			a.lines = bufio.NewReader(a.stdin)
		}
		line, err := a.lines.ReadString('\n')
		if err != nil && line == "" {
			return "", err
		}
		return trim(line), nil
	}
	fmt.Fprint(a.stderr, prompt)
	var line string
	var err error
	if hidden {
		line, err = readHidden(a.stdin)
	} else {
		line, err = readLine(a.stdin)
	}
	return trim(line), err
}

// clipWords is how much text a clip size holds, in words people understand:
// "about 2,500 words" (round figures, rounded down, as the website says it).
func clipWords(bytes int64) string {
	return "about " + thousands(roundDown(float64(bytes)/6)) + " words"
}

// roundDown is the largest round figure (1, 1.5, 2, 2.5, 3, 4, 5, 6, 7.5 or 8
// times a power of ten) that isn't more than n.
func roundDown(n float64) int64 {
	if n < 1 {
		return 0
	}
	mag := int64(1)
	for float64(mag*10) <= n {
		mag *= 10
	}
	best := int64(0)
	for _, f := range []float64{1, 1.5, 2, 2.5, 3, 4, 5, 6, 7.5, 8} {
		if v := int64(f * float64(mag)); float64(v) <= n && v > best {
			best = v
		}
	}
	return best
}

func thousands(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
