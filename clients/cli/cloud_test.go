package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The protocol's Cloud test vectors (docs/protocol.md).
var vectorKDF = kdfParams{Type: "argon2id", Salt: "EBESExQVFhcYGRobHB0eHw", M: 65536, T: 3, P: 4}

func TestCloudVectors(t *testing.T) {
	for _, password := range []string{"correct horse battery stäple", "correct horse battery stäple"} {
		unlock, err := unlockKey(password, vectorKDF)
		if err != nil || hex.EncodeToString(unlock) != "0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0" {
			t.Fatalf("%q: unlock key %x, %v", password, unlock, err)
		}
	}
	unlock, _ := hex.DecodeString("0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0")
	key, wrap, err := signInKeys(unlock)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(key.Seed()); got != "f2f0004abb5ef0a97d85c1438ecc3db4fb301023ab090ba10f0ebd940290dcd7" {
		t.Errorf("sign-in seed %s", got)
	}
	if got := b64(key.Public().(ed25519.PublicKey)); got != "3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY" {
		t.Errorf("public key %s", got)
	}
	if got := b64(ed25519.Sign(key, []byte(loginPrefix+"test-challenge"))); got != "qk3yyxih2QtS_dNLU_zXgM23V5s1ocpSGCjzkpgautOjI29pqKDr-6wUtyHjLjBmqOCPTk7v9Dhl4JRX8fqFBw" {
		t.Errorf("signature %s", got)
	}
	if got := hex.EncodeToString(wrap); got != "2cc0a8282b7cb7a9dbd0493900e80fcca8a7710b9042f68765348f7443a58cc4" {
		t.Errorf("wrap key %s", got)
	}
	content, err := unwrapKey(wrap, "AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY")
	if err != nil || !bytes.Equal(content, vectorKey) {
		t.Errorf("content key %x, %v", content, err)
	}
	if _, err := unwrapKey(make([]byte, 32), "AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY"); err == nil {
		t.Error("another wrap key opened it")
	}
}

func TestRefusesUnsafeKDF(t *testing.T) {
	for _, k := range []kdfParams{
		{Type: "argon2id", Salt: vectorKDF.Salt, M: 32768, T: 3, P: 4},
		{Type: "argon2id", Salt: vectorKDF.Salt, M: 65536, T: 2, P: 4},
		{Type: "argon2id", Salt: vectorKDF.Salt, M: 65536, T: 3, P: 1},
		{Type: "argon2id", Salt: vectorKDF.Salt, M: 262145, T: 3, P: 4},
		{Type: "argon2id", Salt: vectorKDF.Salt, M: 65536, T: 5, P: 4},
		{Type: "argon2id", Salt: vectorKDF.Salt, M: 65536, T: 3, P: 17},
		{Type: "argon2id", Salt: "c2hvcnQ", M: 65536, T: 3, P: 4},
		{Type: "secret"},
	} {
		if _, err := unlockKey("correct horse battery staple", k); err == nil {
			t.Errorf("accepted %+v", k)
		}
	}
}

func TestPlanWording(t *testing.T) {
	for bytes, want := range map[int64]string{16 << 10: "about 2,500 words", 1 << 20: "about 150,000 words", 32 << 10: "about 5,000 words"} {
		if got := clipWords(bytes); got != want {
			t.Errorf("clipWords(%d) = %q", bytes, got)
		}
	}
	var s cloudSelf
	s.Plan, s.Count, s.Limits.Devices, s.Limits.ClipBytes = "free", 2, 3, 16<<10
	if got := describePlan(s); got != "Free plan: 2 of 3 devices, clips up to about 2,500 words." {
		t.Errorf("describePlan: %q", got)
	}
	s.Plan, s.Count, s.Limits.Devices, s.Limits.ClipBytes = "premium", 5, 24, 1<<20
	if got := describePlan(s); got != "Premium: 5 of 24 devices, clips up to about 150,000 words." {
		t.Errorf("describePlan: %q", got)
	}
	err := planFull([]byte(`{"error":"x","plan":"free","limit":3}`), "https://crosscopypaste.com")
	if err == nil || err.Error() != "your free plan has room for 3 devices, and they’re all in use.\nRemove one at https://crosscopypaste.com/app, or go Premium" {
		t.Errorf("planFull: %v", err)
	}
}

// A round trip against a real Cloud server (ccopy-cloud) when
// CCOPY_IT_CLOUD_URL and CCOPY_IT_CLOUD_LOG (its log, where emails' codes go
// without SMTP) are set; SSL_CERT_FILE trusts its certificate.
func TestLiveCloud(t *testing.T) {
	base, logFile := os.Getenv("CCOPY_IT_CLOUD_URL"), os.Getenv("CCOPY_IT_CLOUD_LOG")
	if base == "" || logFile == "" {
		t.Skip("set CCOPY_IT_CLOUD_URL and CCOPY_IT_CLOUD_LOG to test against ccopy-cloud")
	}
	t.Setenv("CCOPY_CLOUD_URL", base)
	// No digits in the address: the code is the only number on its log line.
	email := "ccopy-" + strings.Map(func(r rune) rune { return 'a' + (r - '0') }, time.Now().Format("150405000000")) + "@example.com"
	const password = "Correct horse 7 battery"
	signUp(t, base, logFile, email, password)

	dir := t.TempDir()
	var out, errOut bytes.Buffer
	a := &app{stdout: &out, stderr: &errOut, config: filepath.Join(dir, "config"), now: time.Now}
	run := func(want int, stdin string, args ...string) string {
		t.Helper()
		out.Reset()
		errOut.Reset()
		r, w, _ := os.Pipe()
		w.WriteString(stdin)
		w.Close()
		a.stdin, a.lines = r, nil
		if got := a.run(args); got != want {
			t.Fatalf("ccopy %s: exit %d, want %d; stderr: %s", strings.Join(args, " "), got, want, errOut.String())
		}
		return out.String()
	}
	run(1, email+"\nWrong password 1\n", "login")
	if !strings.Contains(errOut.String(), "wrong email or password") {
		t.Errorf("a wrong password: %s", errOut.String())
	}
	time.Sleep(2500 * time.Millisecond) // the server's wait after a wrong password
	got := run(0, password+"\n", "login", email)
	if want := "Signed in as " + email + ". This computer is “" + deviceName() + "”.\nFree plan: 1 of 3 devices, clips up to about 2,500 words.\n"; got != want {
		t.Errorf("login said %q, want %q", got, want)
	}
	run(1, "", "login", email)
	if !strings.Contains(errOut.String(), "already set up") {
		t.Errorf("signing in twice: %s", errOut.String())
	}
	run(0, "", "push", "hello", "from", "ccopy")
	if got := run(0, "", "pull"); got != "hello from ccopy" {
		t.Errorf("pull = %q", got)
	}

	// Signing in again, typed: it says where it's signed in, and asks to log
	// out first. No changes nothing; yes logs out, then asks for the password
	// (none here: the pipe has only the answer, as a terminal gives a line at a time).
	a.stdinTTY = true
	run(1, "no\n", "login", email)
	if want := "This computer is signed in to Cross Copy Paste Cloud as " + email + ".\nLog out first? (yes/no) ccopy: nothing changed\n"; errOut.String() != want {
		t.Errorf("signing in again, no:\n%q\nwant\n%q", errOut.String(), want)
	}
	if _, err := os.Stat(a.config); err != nil {
		t.Error("no logged out")
	}
	if got := run(1, "yes\n", "login", email); got != "Signed out, and removed this computer from your devices.\n" ||
		!strings.Contains(errOut.String(), "Password: ccopy: no password given") {
		t.Errorf("signing in again, yes: %q %q", got, errOut.String())
	}
	if _, err := os.Stat(a.config); err == nil {
		t.Error("yes didn't log out")
	}

	// Set up with a server of its own: yes goes on to the sign-in, and that
	// server is left only once the sign-in has worked. A mistyped password
	// changes nothing.
	left := make(chan string, 4)
	own := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/device" {
			left <- r.Header.Get("Authorization")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer own.Close()
	ownHost := strings.TrimPrefix(own.URL, "https://")
	ca := filepath.Join(dir, "own-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: own.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	ownSetup := config{URL: own.URL, Token: "own-token", Key: b64(make([]byte, keyBytes)), Name: "Own", CA: ca}
	if err := ownSetup.save(a.config); err != nil {
		t.Fatal(err)
	}
	run(1, "yes\nWrong password 2\n", "login", email)
	if !strings.HasPrefix(errOut.String(), "This computer is set up on your own server, "+ownHost+".\nSign in to Cross Copy Paste Cloud instead?") ||
		!strings.Contains(errOut.String(), "wrong email or password") {
		t.Errorf("from its own server, a wrong password: %q", errOut.String())
	}
	if kept, err := loadConfig(a.config); err != nil || kept.URL != own.URL || len(left) != 0 {
		t.Errorf("a wrong password changed the setup: %+v %v, %d left", kept, err, len(left))
	}
	time.Sleep(2500 * time.Millisecond) // the server's wait after a wrong password
	got = run(0, "yes\n"+password+"\n", "login", email)
	if !strings.HasPrefix(got, "Signed in as "+email+".") || !strings.HasSuffix(got, "This computer left "+ownHost+".\n") {
		t.Errorf("from its own server, signed in: %q", got)
	}
	select {
	case auth := <-left:
		if auth != "Bearer own-token" {
			t.Errorf("its server was told with %q", auth)
		}
	default:
		t.Error("its server wasn't told it left")
	}
	if now, err := loadConfig(a.config); err != nil || !now.onCloud() || now.CA != "" {
		t.Errorf("after signing in from its own server: %+v %v", now, err)
	}
	if _, err := os.Stat(ca); err == nil {
		t.Error("its server's certificate was kept")
	}
	a.stdinTTY = false
	run(0, "", "logout")

	// Fill the free plan from elsewhere; then there's no room for this one.
	for i := range 3 {
		other := &app{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, config: filepath.Join(dir, "other", string(rune('a'+i))), now: time.Now}
		r, w, _ := os.Pipe()
		w.WriteString(password + "\n")
		w.Close()
		other.stdin = r
		if code := other.run([]string{"login", email}); code != 0 {
			t.Fatalf("filling the plan: %s", other.stderr)
		}
	}
	run(1, password+"\n", "login", email)
	if !strings.Contains(errOut.String(), "your free plan has room for 3 devices, and they’re all in use.\nRemove one at "+base+"/app, or go Premium") {
		t.Errorf("a full plan: %s", errOut.String())
	}
	if _, err := os.Stat(a.config); err == nil {
		t.Error("a refused sign-in saved settings")
	}
	if got := run(1, "", "logout"); got != "" || !strings.Contains(errOut.String(), "isn't signed in") {
		t.Errorf("logout when signed out: %q %s", got, errOut.String())
	}
}

// signUp creates an account the way the apps do, reading the code from the
// server's log.
func signUp(t *testing.T, base, logFile, email, password string) {
	t.Helper()
	c, err := newClient(base, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := len(codeLines(logFile))
	var asked struct {
		Attempt string `json:"attempt"` // ties the code to this request (docs/protocol.md, Accounts)
	}
	if err := c.callJSON(http.MethodPost, "/api/signup", map[string]string{"email": email}, &asked); err != nil || asked.Attempt == "" {
		t.Fatalf("sign-up: %v %+v", err, asked)
	}
	code := waitForCode(t, logFile, before)
	salt := make([]byte, 16)
	rand.Read(salt)
	k := kdfParams{Type: "argon2id", Salt: b64(salt), M: 65536, T: 3, P: 4}
	unlock, _ := unlockKey(password, k)
	signKey, wrapKey, _ := signInKeys(unlock)
	aead, _ := gcm(wrapKey)
	iv := make([]byte, 12)
	rand.Read(iv)
	content := make([]byte, 32)
	rand.Read(content)
	wrapped := append(iv, aead.Seal(nil, iv, content, wrapAAD)...)
	if _, err := c.call(http.MethodPost, "/api/signup/finish", map[string]any{
		"email": email, "attempt": asked.Attempt, "code": code, "kdf": k,
		"publicKey": b64(signKey.Public().(ed25519.PublicKey)), "wrappedKey": b64(wrapped),
	}); err != nil {
		t.Fatal(err)
	}
}

// codeLines are the codes in the server's log, oldest first (addresses are
// masked there, so a test takes the next new one).
func codeLines(logFile string) []string {
	re := regexp.MustCompile(`"(\d{6}) is your Cross Copy Paste code"`)
	data, _ := os.ReadFile(logFile)
	var codes []string
	for _, m := range re.FindAllStringSubmatch(string(data), -1) {
		codes = append(codes, m[1])
	}
	return codes
}

func waitForCode(t *testing.T, logFile string, before int) string {
	t.Helper()
	for range 50 {
		if codes := codeLines(logFile); len(codes) > before {
			return codes[len(codes)-1]
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no new code in %s", logFile)
	return ""
}

// A password is taken as typed, spaces and all, as the other apps take it;
// the email address is trimmed.
func TestPasswordAsTyped(t *testing.T) {
	r, w, _ := os.Pipe()
	w.WriteString("  ana@example.com \r\n  My Passw0rd with spaces  \r\n")
	w.Close()
	a := &app{stdin: r}
	if email, err := a.ask("Email: ", false); err != nil || email != "ana@example.com" {
		t.Errorf("email %q, %v", email, err)
	}
	if password, err := a.ask("Password: ", true); err != nil || password != "  My Passw0rd with spaces  " {
		t.Errorf("password %q, %v", password, err)
	}
}

// logout with the server away (or too old for it) changes nothing, and says
// how to get round it; so does login on a machine that's set up.
func TestLogoutWithTheServerAway(t *testing.T) {
	status := http.StatusServiceUnavailable
	path := setUpOn(t, func(w http.ResponseWriter, r *http.Request) {
		answer(w, status, map[string]any{"error": "down for maintenance", "min": "9.9.9"})
	})
	var errOut bytes.Buffer
	a := &app{stdout: io.Discard, stderr: &errOut, config: path, now: time.Now}
	for code, want := range map[int]string{
		http.StatusServiceUnavailable: "ccopy: down for maintenance. Nothing changed: try again later. If that server is gone for good, set this machine up with a new setup code instead: ccopy setup\n",
		http.StatusUpgradeRequired:    "ccopy: this version of ccopy is too old for the server, which needs 9.9.9 or newer. Update it: ccopy update\n",
	} {
		status = code
		errOut.Reset()
		if exit := a.run([]string{"logout"}); exit != 1 || errOut.String() != want {
			t.Errorf("HTTP %d: exit %d, %q", code, exit, errOut.String())
		}
		if _, err := loadConfig(path); err != nil {
			t.Errorf("HTTP %d: the settings went: %v", code, err)
		}
	}
	errOut.Reset()
	a.run([]string{"login"})
	if got := errOut.String(); !strings.HasSuffix(got, ". To sign in again, first: ccopy logout (or, if that server is gone, use a setup code from the Cloud's Add device: ccopy setup)\n") {
		t.Errorf("login when set up: %q", got)
	}
}
