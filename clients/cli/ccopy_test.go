package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The protocol's test vector (docs/protocol.md), as every other app checks it.
var vectorKey, _ = unb64("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")

func TestDecryptsTheVectorClip(t *testing.T) {
	got, err := open("AAECAwQFBgcICQoL", "WeCzm3KL6ov-kAiKK2slOmgyniQACCDvJXfkxio2yWov9A", vectorKey)
	if err != nil || got != "Hello, 世界 👋" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSealsClipsThatOpenAgain(t *testing.T) {
	a, err := seal("Hello, 世界 👋", vectorKey)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := seal("Hello, 世界 👋", vectorKey)
	if a.IV == b.IV {
		t.Error("the IV must be fresh every time")
	}
	if a.Chars != 11 {
		t.Errorf("chars = %d, want 11", a.Chars)
	}
	if got, err := open(a.IV, a.Data, vectorKey); err != nil || got != "Hello, 世界 👋" {
		t.Errorf("round trip: %q, %v", got, err)
	}
	if _, err := open(a.IV, a.Data, make([]byte, 32)); err != errDecrypt {
		t.Errorf("another key: %v", err)
	}
	data, _ := unb64(a.Data)
	data[0] ^= 1
	if _, err := open(a.IV, b64(data), vectorKey); err != errDecrypt {
		t.Errorf("tampered: %v", err)
	}
}

func code(t *testing.T, change func(map[string]any)) string {
	t.Helper()
	o := map[string]any{"v": 1, "u": "https://clips.example.com", "t": "tok-ABC_123", "k": "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", "n": "Ana’s laptop", "e": 1_800_000_000}
	if change != nil {
		change(o)
	}
	js, _ := json.Marshal(o)
	return "ccopy1-" + b64(js)
}

func TestReadsSetupCodesAndLinks(t *testing.T) {
	c := code(t, nil)
	for _, s := range []string{c, "  " + c + "\n", "ccopy://setup#" + c, "https://clips.example.com/join#" + c} {
		sc, err := parseSetupCode(s)
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		if sc.URL != "https://clips.example.com" || sc.Token != "tok-ABC_123" || sc.Name != "Ana’s laptop" || len(sc.Key) != 32 || !sc.Expires.Equal(time.Unix(1_800_000_000, 0)) {
			t.Errorf("%q: %+v", s, sc)
		}
	}
}

// Directly on the network, the setup code says which certificate is the
// server's own: that one is trusted without asking, and no other.
func TestTrustsTheCertificateInTheSetupCode(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		own := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
		switch r.URL.Path {
		case "/ca.crt":
			w.Write(own)
			w.Write(own) // only the one that's checked may be trusted
		case "/device/claim":
			io.WriteString(w, `{"id":"1","name":"Laptop","token":"own-token"}`)
		case "/device":
			io.WriteString(w, `{"id":"1","name":"Laptop"}`)
		}
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	for _, tc := range []struct {
		name string
		sum  []byte
		ok   bool
	}{{"the server's", sum[:], true}, {"another", make([]byte, 32), false}} {
		sc, err := parseSetupCode(code(t, func(o map[string]any) { o["u"], o["c"] = srv.URL, b64(tc.sum) }))
		if err != nil {
			t.Fatal(err)
		}
		_, token, ca, err := (&app{}).connect(sc, nil)
		switch {
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), "isn't your server's")):
			t.Errorf("%s: %v", tc.name, err)
		case tc.ok && (err != nil || token != "own-token" || strings.Count(string(ca), "BEGIN") != 1):
			t.Errorf("%s: %q, %s, %v", tc.name, token, ca, err)
		}
	}
}

// A setup code doesn't replace another setup without asking, and changes
// nothing if the answer is no.
func TestAsksBeforeLeavingAnotherSetup(t *testing.T) {
	var srv *httptest.Server
	removed := 0
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + r.URL.Path {
		case "GET/ca.crt":
			pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
		case "POST/device/claim":
			io.WriteString(w, `{"id":"1","name":"Laptop","token":"own-token"}`)
		case "GET/device":
			io.WriteString(w, `{"id":"1","name":"Laptop","email":"ana@example.com"}`)
		case "DELETE/device":
			removed++
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	sc := code(t, func(o map[string]any) { o["u"], o["c"] = srv.URL, b64(sum[:]) })
	const other = "CCOPY_URL=https://clips.example.com\nCCOPY_TOKEN=t\nCCOPY_KEY=39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA\n"
	for _, tc := range []struct {
		name, before string
		args         []string
		answer       bool
		asked, ok    bool
	}{
		{name: "new", ok: true},
		{name: "no", before: other, asked: true},
		{name: "yes", before: other, answer: true, asked: true, ok: true},
		{name: "--yes", before: other, args: []string{"--yes"}, ok: true},
		{name: "the same server", before: strings.Replace(other, "https://clips.example.com", srv.URL, 1), ok: true},
	} {
		removed = 0
		path := filepath.Join(t.TempDir(), "config")
		if tc.before != "" {
			os.WriteFile(path, []byte(tc.before), 0o600)
		}
		question := ""
		var out strings.Builder
		a := &app{stdout: &out, stderr: io.Discard, config: path, now: func() time.Time { return time.Unix(1_700_000_000, 0) },
			confirm: func(q string) (bool, error) { question = q; return tc.answer, nil }}
		err := a.setup(append(tc.args, sc))
		saved, _ := os.ReadFile(path)
		if (err == nil) != tc.ok || (question != "") != tc.asked {
			t.Errorf("%s: %v, asked %q", tc.name, err, question)
		}
		if tc.asked && (!strings.Contains(question, hostOf(srv.URL)) || !strings.Contains(question, "clips.example.com") || strings.Contains(question, "ana@example.com")) {
			t.Errorf("%s: asked %q", tc.name, question)
		}
		if !tc.ok && (string(saved) != tc.before || removed != 1) {
			t.Errorf("%s: %q, removed %d times", tc.name, saved, removed)
		}
		if tc.ok && (!strings.Contains(string(saved), "own-token") || removed != 0) {
			t.Errorf("%s: %q, removed %d times", tc.name, saved, removed)
		}
	}
}

// Only an address exactly as a browser writes it: the same list in every app.
func TestServerAddresses(t *testing.T) {
	for _, u := range []string{"https://crosscopypaste.com", "https://192.168.1.10:8443", "https://tower.local:8443", "https://nas", "https://[fd00::10]:8443", "https://xn--caf-dma.example"} {
		if !isServerURL(u) {
			t.Errorf("refused %q", u)
		}
	}
	for _, u := range []string{"https://crosscopypaste.com@evil.example", "https://crosscopypaste.com\\@evil.example", "https://CrossCopyPaste.com", "https://crosscopypaste.com.", "https://crosscopypaste.com:443", "https://h:0443", "https://h:99999", "https://h:", "https://a b", "https://-h", "https://h_x", "https://h/", "https://h?x", "https://%68", "https://", "HTTPS://h", "https://h..x", "https://h\n", "https://caf\u00e9.example"} {
		if isServerURL(u) {
			t.Errorf("took %q", u)
		}
	}
}

func TestRejectsWhatIsntASetupCode(t *testing.T) {
	set := func(k string, v any) func(map[string]any) {
		return func(o map[string]any) {
			if v == nil {
				delete(o, k)
			} else {
				o[k] = v
			}
		}
	}
	for _, s := range []string{
		"", "hello", "ccopy1-", "ccopy1-not base64!", "ccopy2-" + strings.TrimPrefix(code(t, nil), "ccopy1-"),
		code(t, set("v", 2)), code(t, set("u", "http://insecure.example")), code(t, set("u", "https://h/path")),
		code(t, set("k", "c2hvcnQ")), code(t, set("t", "")), code(t, set("n", nil)), code(t, set("e", nil)),
		code(t, set("c", "c2hvcnQ")), code(t, set("c", 1)), code(t, set("e", 1e30)), code(t, set("n", strings.Repeat("x", 41))), code(t, set("n", "a\u202eb")),
		// A certificate of its own for the Cloud.
		code(t, func(o map[string]any) { o["u"], o["c"] = cloudAddress, b64(make([]byte, 32)) }),
	} {
		if _, err := parseSetupCode(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestConfigIsPrivateAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ccopy", "config")
	want := config{URL: "https://h:8443", Token: "tok", Key: b64(vectorKey), CA: "ca.crt"}
	if err := want.save(path); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("config mode %v, want 600", st.Mode().Perm())
	}
	got, err := loadConfig(path)
	want.CA = filepath.Join(filepath.Dir(path), "ca.crt")
	if err != nil || got != want {
		t.Errorf("got %+v, %v", got, err)
	}
	os.WriteFile(path, []byte("CCOPY_URL=https://h\nCCOPY_TOKEN=old\nCCOPY_CA=ca.crt\n"), 0o600)
	if _, err := loadConfig(path); err == nil || !strings.Contains(err.Error(), "old ccopy") {
		t.Errorf("an old config: %v", err)
	}
	if _, err := loadConfig(filepath.Join(t.TempDir(), "none")); err == nil || !strings.Contains(err.Error(), "ccopy setup") {
		t.Errorf("no config: %v", err)
	}
}

func TestWording(t *testing.T) {
	for n, want := range map[int]string{1: "1 character", 87: "87 characters", 1204: "1,204 characters", 1234567: "1,234,567 characters"} {
		if got := chars(n); got != want {
			t.Errorf("chars(%d) = %q", n, got)
		}
	}
	k := &clip{Chars: 87, From: "Windows desktop", FromApp: "windows/0.2.0", Age: 125, ExpiresIn: 475}
	if got := describeClip(k); got != "clip waiting: 87 characters from Windows desktop (Windows app), sent 2 min ago, expires in 7 min" {
		t.Errorf("describeClip: %q", got)
	}
	if got := describeClip(&clip{From: "Web browser", Age: 5}); got != "clip waiting from Web browser, sent just now" {
		t.Errorf("describeClip (web): %q", got)
	}
	if got := span(80 * time.Minute); got != "1 h 20 min" {
		t.Errorf("span: %q", got)
	}
}

// A round trip against a real server when CCOPY_IT_SETUP_CODE (a fresh code
// for a new device) and CCOPY_IT_CA (the server's ca.crt) are set.
func TestLiveServer(t *testing.T) {
	setupCode, caFile := os.Getenv("CCOPY_IT_SETUP_CODE"), os.Getenv("CCOPY_IT_CA")
	if setupCode == "" || caFile == "" {
		t.Skip("set CCOPY_IT_SETUP_CODE and CCOPY_IT_CA to test against a server")
	}
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	a := &app{stdout: &out, stderr: &errOut, config: filepath.Join(dir, "config"), now: time.Now}
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		errOut.Reset()
		if got := a.run(args); got != want {
			t.Fatalf("ccopy %s: exit %d, want %d; stderr: %s", strings.Join(args, " "), got, want, errOut.String())
		}
		return out.String()
	}
	if got := run(0, "setup", "--ca", caFile, setupCode); !strings.Contains(got, "Set up as") {
		t.Fatalf("setup said %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "ca.crt")); err != nil {
		t.Errorf("ca.crt wasn't kept: %v", err)
	}
	run(1, "setup", "--ca", caFile, setupCode) // a code works once
	if !strings.Contains(errOut.String(), "doesn't know this setup code") {
		t.Errorf("reusing the code: %s", errOut.String())
	}
	if got := run(0, "name", "  Test", "  laptop "); got != "" {
		t.Errorf("rename printed %q", got)
	}
	if got := run(0, "name"); got != "Test laptop\n" {
		t.Errorf("name = %q", got)
	}
	run(0, "push", "from", "the", "terminal", "ünïcödé", "🎉")
	if got := run(0, "status"); !strings.HasPrefix(got, "clip waiting: 27 characters from Test laptop (Linux app), sent just now") {
		t.Errorf("status = %q", got)
	}
	if got := run(0, "pull"); got != "from the terminal ünïcödé 🎉" {
		t.Errorf("pull = %q", got)
	}
	run(0, "clear")
	if got := run(0, "status"); got != "nothing waiting\n" {
		t.Errorf("status after clear = %q", got)
	}
	run(exitNothing, "pull")

	cfg, _ := loadConfig(a.config)
	cfg.Token = "not-a-token"
	cfg.save(a.config)
	run(1, "status")
	if !strings.Contains(errOut.String(), "was removed") {
		t.Errorf("a wrong token: %s", errOut.String())
	}
}
