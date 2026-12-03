package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"net/http"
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

	// Fill the free plan from elsewhere; then there's no room for this one.
	run(0, "", "logout")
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
	if _, err := c.call(http.MethodPost, "/api/signup", map[string]string{"email": email}); err != nil {
		t.Fatal(err)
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
		"email": email, "code": code, "kdf": k,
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
