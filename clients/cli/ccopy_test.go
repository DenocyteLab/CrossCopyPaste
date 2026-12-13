package main

import (
	"bytes"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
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

const vectorText = "Hello, 世界 👋"

var vectorHeader = clipHeader{At: 1_796_000_000_000, From: "Pixel 9", App: "android/0.3.0"}

func TestDecryptsTheVectorClip(t *testing.T) {
	got, err := open("AAECAwQFBgcICQoL", "aqe-gz-d-1h_MN8vl3vllcmJ1PjTNOgdQDFkareOnaUVov9iBh6NniuP558fHRUc5SjaARiNqtgHA3yE1gc048zLfhZKv66PpYNM3-Me4Po8EkTE8i1sfogVVi6aYw",
		vectorKey, time.UnixMilli(vectorHeader.At), time.Minute)
	if err != nil || got != (opened{vectorHeader, vectorText}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSealsClipsThatOpenAgain(t *testing.T) {
	sent := time.UnixMilli(vectorHeader.At)
	a, err := seal(vectorText, vectorKey, vectorHeader)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := seal(vectorText, vectorKey, vectorHeader)
	if a.IV == b.IV {
		t.Error("the IV must be fresh every time")
	}
	if a.Chars != 11 {
		t.Errorf("chars = %d, want 11", a.Chars)
	}
	if got, err := open(a.IV, a.Data, vectorKey, sent, time.Minute); err != nil || got != (opened{vectorHeader, vectorText}) {
		t.Errorf("round trip: %+v, %v", got, err)
	}
	if _, err := open(a.IV, a.Data, make([]byte, 32), sent, time.Minute); err != errDecrypt {
		t.Errorf("another key: %v", err)
	}
	// Too old, or from the future: the server may have kept it.
	for after, want := range map[time.Duration]error{time.Minute: nil, -time.Minute: nil, time.Minute + time.Second: errStale, -time.Minute - time.Second: errStale} {
		if _, err := open(a.IV, a.Data, vectorKey, sent.Add(after), time.Minute); err != want {
			t.Errorf("opened %v later: %v", after, err)
		}
	}
	data, _ := unb64(a.Data)
	data[0] ^= 1
	if _, err := open(a.IV, b64(data), vectorKey, sent, time.Minute); err != errDecrypt {
		t.Errorf("tampered: %v", err)
	}
}

// A clip without the line that says who sent it, or with things that don't show.
func TestClipHeaders(t *testing.T) {
	now := time.UnixMilli(vectorHeader.At)
	try := func(plain string) (opened, error) {
		aead, _ := gcm(vectorKey)
		iv := make([]byte, 12)
		return open(b64(iv), b64(aead.Seal(nil, iv, []byte(plain), clipAAD)), vectorKey, now, time.Minute)
	}
	for _, bad := range []string{"hi", "\nhi", "{}\nhi", `{"at":"1","from":"x","app":""}` + "\nhi", strings.Repeat(" ", 300) + `{"at":1796000000000,"from":"x","app":""}` + "\nhi"} {
		if _, err := try(bad); err != errDecrypt {
			t.Errorf("%q: %v", bad, err)
		}
	}
	got, err := try(`{"at":1796000000000,"from":"a\u202eb\u0007` + strings.Repeat("c", 60) + `","app":"Bad App"}` + "\nline 1\nline 2")
	if err != nil || got.From != "ab"+strings.Repeat("c", maxName-2) || got.App != "" || got.Text != "line 1\nline 2" {
		t.Errorf("%+v %v", got, err)
	}
}

// A setup code's secret opens the content key the server hands out.
func TestOpensTheVectorSetupKey(t *testing.T) {
	secret := make([]byte, 32)
	for i := range secret {
		secret[i] = byte(0x60 + i)
	}
	const wrapped = "AAECAwQFBgcICQoLm554W_ilCxLpsgT8u_T6HJ9vw8a1p-3A6Is1qtdm9nxkvI-y-ts5ZZu3FRVtqVNy"
	if key, err := setupKey(secret, wrapped); err != nil || !bytes.Equal(key, vectorKey) {
		t.Fatalf("%x %v", key, err)
	}
	if _, err := setupKey(make([]byte, 32), wrapped); err == nil || !strings.Contains(err.Error(), "setup code") {
		t.Fatalf("another secret: %v", err)
	}
}

// wrappedFor is the content key as the server hands it out for code's secret.
func wrappedFor(t *testing.T) string {
	t.Helper()
	wrap, _ := hkdf.Key(sha256.New, vectorKey, []byte(hkdfSalt), "ccopy v2 setup", 32) // code's secret is vectorKey
	aead, _ := gcm(wrap)
	iv := make([]byte, 12)
	return b64(aead.Seal(iv, iv, vectorKey, wrapAAD))
}

func code(t *testing.T, change func(map[string]any)) string {
	t.Helper()
	o := map[string]any{"v": 2, "u": "https://clips.example.com", "t": "tok-ABC_123", "k": "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", "n": "Ana’s laptop", "e": 1_800_000_000}
	if change != nil {
		change(o)
	}
	js, _ := json.Marshal(o)
	return "ccopy2-" + b64(js)
}

func TestReadsSetupCodesAndLinks(t *testing.T) {
	c := code(t, nil)
	for _, s := range []string{c, "  " + c + "\n", "ccopy://setup#" + c, "https://clips.example.com/join#" + c} {
		sc, err := parseSetupCode(s)
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		if sc.URL != "https://clips.example.com" || sc.Token != "tok-ABC_123" || sc.Name != "Ana’s laptop" || len(sc.Secret) != 32 || !sc.Expires.Equal(time.Unix(1_800_000_000, 0)) {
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
			io.WriteString(w, `{"id":"1","name":"Laptop","token":"own-token","wrappedKey":"`+wrappedFor(t)+`"}`)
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
		_, token, key, ca, err := (&app{}).connect(sc, nil)
		switch {
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), "isn't your server's")):
			t.Errorf("%s: %v", tc.name, err)
		case tc.ok && (err != nil || token != "own-token" || !bytes.Equal(key, vectorKey) || strings.Count(string(ca), "BEGIN") != 1):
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
			io.WriteString(w, `{"id":"1","name":"Laptop","token":"own-token","wrappedKey":"`+wrappedFor(t)+`"}`)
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
	codeFile := filepath.Join(t.TempDir(), "code")
	os.WriteFile(codeFile, []byte(sc+"\n"), 0o600)
	const other = "CCOPY_URL=https://clips.example.com\nCCOPY_TOKEN=t\nCCOPY_KEY=39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA\n"
	same := strings.Replace(other, "https://clips.example.com", srv.URL, 1) + "CCOPY_CA=ca.crt\n"
	servers := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	another := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("another certificate")})
	for _, tc := range []struct {
		name, before string
		trusted      []byte // ca.crt before; the server's if nil
		args         []string
		answer       bool
		asked, ok    bool
	}{
		{name: "new", ok: true},
		{name: "no", before: other, asked: true},
		{name: "yes", before: other, answer: true, asked: true, ok: true},
		{name: "--yes", before: other, args: []string{"--yes"}, ok: true},
		{name: "the same server", before: same, ok: true},
		// Somebody else may be answering at the same address.
		{name: "another certificate, no", before: same, trusted: another, asked: true},
		{name: "another certificate, yes", before: same, trusted: another, answer: true, asked: true, ok: true},
		{name: "another certificate, --yes", before: same, trusted: another, args: []string{"--yes"}, ok: true},
		{name: "a certificate of its own now", before: strings.TrimSuffix(same, "CCOPY_CA=ca.crt\n"), asked: true},
	} {
		removed = 0
		path := filepath.Join(t.TempDir(), "config")
		trusted := servers
		if tc.trusted != nil {
			trusted = tc.trusted
		}
		if tc.before != "" {
			os.WriteFile(path, []byte(tc.before), 0o600)
			os.WriteFile(filepath.Join(filepath.Dir(path), "ca.crt"), trusted, 0o600)
		}
		question := ""
		var out strings.Builder
		a := &app{stdout: &out, stderr: io.Discard, config: path, now: func() time.Time { return time.Unix(1_700_000_000, 0) },
			confirm: func(q string) (bool, error) { question = q; return tc.answer, nil }}
		a.stdin, _ = os.Open(codeFile)
		err := a.setup(tc.args)
		a.stdin.Close()
		saved, _ := os.ReadFile(path)
		if (err == nil) != tc.ok || (question != "") != tc.asked {
			t.Errorf("%s: %v, asked %q", tc.name, err, question)
		}
		// Leaving another server names both; another certificate at the same
		// address says so instead.
		why := "clips.example.com"
		if strings.Contains(tc.before, srv.URL) {
			why = "\nThis server's certificate changed. Join only if you set it up again.\n"
		}
		if tc.asked && (!strings.Contains(question, hostOf(srv.URL)) || !strings.Contains(question, why) || strings.Contains(question, "ana@example.com")) {
			t.Errorf("%s: asked %q", tc.name, question)
		}
		if !tc.ok && (string(saved) != tc.before || removed != 1) {
			t.Errorf("%s: %q, removed %d times", tc.name, saved, removed)
		}
		wantCA := trusted // as it was
		if tc.ok {
			wantCA = servers
		}
		if ca, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "ca.crt")); tc.before != "" && !bytes.Equal(ca, wantCA) {
			t.Errorf("%s: ca.crt is %q", tc.name, ca)
		}
		// Re-set-up on the same server: the place it had there goes.
		left := 0
		if tc.name == "the same server" {
			left = 1
		}
		if tc.ok && (!strings.Contains(string(saved), "own-token") || !strings.Contains(string(saved), "CCOPY_KEY="+b64(vectorKey)) || removed != left) {
			t.Errorf("%s: %q, removed %d times", tc.name, saved, removed)
		}
	}
}

// Only an address exactly as a browser writes it: the same list in every app.
// The Cloud's host and its subdomains, on any port, only as the Cloud's own
// address: otherwise a code for them would count as somebody's own server.
func TestServerAddresses(t *testing.T) {
	for _, u := range []string{"https://crosscopypaste.com", "https://192.168.1.10:8443", "https://tower.local:8443", "https://nas", "https://[fd00::10]:8443", "https://xn--caf-dma.example",
		"https://xcrosscopypaste.com", "https://mycrosscopypaste.com", "https://crosscopypaste.com.example", "https://crosscopypaste.co"} {
		if !isServerURL(u) {
			t.Errorf("refused %q", u)
		}
	}
	for _, u := range []string{"https://crosscopypaste.com@evil.example", "https://crosscopypaste.com\\@evil.example", "https://CrossCopyPaste.com", "https://crosscopypaste.com.", "https://crosscopypaste.com:443", "https://h:0443", "https://h:99999", "https://h:", "https://a b", "https://-h", "https://h_x", "https://h/", "https://h?x", "https://%68", "https://", "HTTPS://h", "https://h..x", "https://h\n", "https://caf\u00e9.example",
		"https://crosscopypaste.com:8443", "https://www.crosscopypaste.com", "https://www.crosscopypaste.com:8443", "https://clips.crosscopypaste.com:8443", "https://a.b.crosscopypaste.com"} {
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
		"", "hello", "ccopy2-", "ccopy2-not base64!", "ccopy1-" + strings.TrimPrefix(code(t, nil), "ccopy2-"),
		code(t, set("v", 1)), code(t, set("u", "http://insecure.example")), code(t, set("u", "https://h/path")),
		code(t, set("k", "c2hvcnQ")), code(t, set("t", "")), code(t, set("n", nil)), code(t, set("e", nil)),
		code(t, set("c", "c2hvcnQ")), code(t, set("c", 1)), code(t, set("e", 1e30)), code(t, set("n", "a\u202eb")),
		// A certificate of its own for the Cloud, or the Cloud's host at another address.
		code(t, func(o map[string]any) { o["u"], o["c"] = cloudAddress, b64(make([]byte, 32)) }),
		code(t, set("u", "https://www.crosscopypaste.com")), code(t, set("u", "https://crosscopypaste.com:8443")),
		code(t, func(o map[string]any) { o["u"], o["c"] = "https://www.crosscopypaste.com", b64(make([]byte, 32)) }),
	} {
		if _, err := parseSetupCode(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	// A long name (from a server that allows one) is cut, not refused.
	if sc, err := parseSetupCode(code(t, set("n", strings.Repeat("x", 41)))); err != nil || sc.Name != strings.Repeat("x", maxName) {
		t.Errorf("a long name: %q %v", sc.Name, err)
	}
}

func TestConfigIsPrivateAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ccopy", "config")
	want := config{URL: "https://h:8443", Token: "tok", Key: b64(vectorKey), Name: "Ana’s laptop", CA: "ca.crt"}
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
	if _, err := loadConfig(path); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Errorf("no key: %v", err)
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
	sent := time.UnixMilli(vectorHeader.At)
	o := opened{clipHeader{At: vectorHeader.At, From: "Windows desktop", App: "windows/0.3.0"}, strings.Repeat("x", 87)}
	if got := describeClip(o, sent.Add(125*time.Second), 475); got != "clip waiting: 87 characters from Windows desktop (Windows app), sent 2 min ago, expires in 7 min" {
		t.Errorf("describeClip: %q", got)
	}
	o = opened{clipHeader{At: vectorHeader.At, From: "Web browser"}, "x"}
	if got := describeClip(o, sent.Add(-5*time.Second), 600); got != "clip waiting: 1 character from Web browser, sent just now, expires in 10 min" {
		t.Errorf("describeClip (web): %q", got)
	}
	if got := span(80 * time.Minute); got != "1 h 20 min" {
		t.Errorf("span: %q", got)
	}
}

// A round trip against a real server when CCOPY_IT_SETUP_CODE (a fresh code
// for a new device) is set.
func TestLiveServer(t *testing.T) {
	setupCode := os.Getenv("CCOPY_IT_SETUP_CODE")
	if setupCode == "" {
		t.Skip("set CCOPY_IT_SETUP_CODE to test against a server")
	}
	dir := t.TempDir()
	codeFile := filepath.Join(dir, "code")
	os.WriteFile(codeFile, []byte(setupCode), 0o600)
	var out, errOut bytes.Buffer
	a := &app{stdout: &out, stderr: &errOut, config: filepath.Join(dir, "config"), now: time.Now}
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		errOut.Reset()
		a.stdin, _ = os.Open(codeFile)
		defer a.stdin.Close()
		if got := a.run(args); got != want {
			t.Fatalf("ccopy %s: exit %d, want %d; stderr: %s", strings.Join(args, " "), got, want, errOut.String())
		}
		return out.String()
	}
	if got := run(0, "setup"); !strings.Contains(got, "Set up as") {
		t.Fatalf("setup said %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "ca.crt")); err != nil {
		t.Errorf("ca.crt wasn't kept: %v", err)
	}
	run(1, "setup") // a code works once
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
	if got := run(0, "status"); !strings.HasPrefix(got, "clip waiting: 27 characters from Test laptop (Command line), sent just now") {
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

// A server that finds ccopy too old says which version it needs, and ccopy
// says how to update; it names itself "cli" on every system.
func TestTooOldForTheServer(t *testing.T) {
	var app string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app = r.Header.Get("X-Ccopy-App")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUpgradeRequired)
		w.Write([]byte(`{"error": "too old", "update": true, "min": "9.9.9"}`))
	}))
	defer srv.Close()
	c := &client{base: srv.URL, host: "example.com", token: "t", http: srv.Client()}
	_, err := c.call(http.MethodGet, "/clip", nil)
	if err == nil || !strings.Contains(err.Error(), "needs 9.9.9 or newer") || !strings.Contains(err.Error(), "ccopy update") {
		t.Fatalf("%v", err)
	}
	if app != "cli/"+version {
		t.Fatalf("X-Ccopy-App: %q", app)
	}
}

// A machine claims setup codes with the same value each time, and other
// machines can't make it.
func TestClaimValue(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "ccopy", "config")
	key := claimKey(config)
	if again := claimKey(config); string(again) != string(key) {
		t.Fatal("a new claim key each time")
	}
	if fi, err := os.Stat(filepath.Join(dir, "ccopy", "claim-key")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("claim-key: %v %v", fi, err)
	}
	a, b := claimValue(key, "setup-token"), claimValue(claimKey(filepath.Join(t.TempDir(), "config")), "setup-token")
	if a == b || a != claimValue(key, "setup-token") || len(a) != 43 {
		t.Fatalf("claim values %q %q", a, b)
	}
}

// setUpOn sets a machine up on a server of one's own that answers with
// handle, and returns where its settings are.
func setUpOn(t *testing.T, handle http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(handle)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	path := filepath.Join(t.TempDir(), "config")
	os.WriteFile(filepath.Join(filepath.Dir(path), "ca.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	if err := (config{URL: srv.URL, Token: "t", Key: b64(vectorKey), Name: "Laptop", CA: "ca.crt"}).save(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// answer writes v as JSON, with the status code.
func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// Text from a server reaches the terminal without what doesn't show: its
// escape sequences could retitle the window, clear the screen or draw a
// prompt of its own.
func TestCleansServerText(t *testing.T) {
	const escapes = "\x1b]0;title\x07\x1b[2J\r\n‮"
	path := setUpOn(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + r.URL.Path {
		case "GET/device":
			answer(w, http.StatusOK, map[string]any{"id": "1", "name": "Lap" + escapes + "top"})
		case "PATCH/device":
			answer(w, http.StatusOK, map[string]any{"id": "1", "name": escapes + "Desk"})
		case "DELETE/clip":
			answer(w, http.StatusBadRequest, map[string]any{"error": "no" + escapes + "pe"})
		case "GET/clip":
			answer(w, http.StatusUpgradeRequired, map[string]any{"error": "too old", "min": "9.9.9" + escapes})
		}
	})
	var out, errOut bytes.Buffer
	a := &app{stdout: &out, stderr: &errOut, stderrTTY: true, config: path, now: time.Now}
	for _, tc := range []struct {
		args       []string
		code       int
		out, error string
	}{
		{[]string{"name"}, 0, "Lap]0;title[2Jtop\n", ""},
		{[]string{"name", "Desk"}, 0, "", "ccopy: renamed to ]0;title[2JDesk\n"},
		{[]string{"clear"}, 1, "", "ccopy: no]0;title[2Jpe\n"},
		{[]string{"pull"}, 1, "", "ccopy: this version of ccopy is too old for the server, which needs 9.9.9]0;title[2J or newer. Update it: ccopy update\n"},
	} {
		out.Reset()
		errOut.Reset()
		if code := a.run(tc.args); code != tc.code || out.String() != tc.out || errOut.String() != tc.error {
			t.Errorf("ccopy %s: exit %d, %q, %q", strings.Join(tc.args, " "), code, out.String(), errOut.String())
		}
	}
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

// pull prints the clip as it came, like cat, and fails when it can't be
// written all: a script would otherwise go on with what's there.
func TestPullWritesTheClipOrFails(t *testing.T) {
	const text = "line 1\n\x1b[1mline 2\x1b[0m"
	path := setUpOn(t, func(w http.ResponseWriter, r *http.Request) {
		s, _ := seal(text, vectorKey, clipHeader{At: time.Now().UnixMilli(), From: "Phone", App: "android/0.5.0"})
		answer(w, http.StatusOK, map[string]any{"iv": s.IV, "data": s.Data, "expiresIn": 600})
	})
	var out, errOut bytes.Buffer
	a := &app{stdout: &out, stderr: &errOut, config: path, now: time.Now}
	if code := a.run([]string{"pull"}); code != 0 || out.String() != text {
		t.Errorf("pull: exit %d, %q, %s", code, out.String(), errOut.String())
	}
	for _, tty := range []bool{false, true} {
		errOut.Reset()
		a.stdout, a.stdoutTTY = fullDisk{}, tty
		if code := a.run([]string{"pull"}); code != 1 || !strings.Contains(errOut.String(), "no space left") {
			t.Errorf("pull to a full disk: exit %d, %s", code, errOut.String())
		}
	}
}

// A setup whose settings can't be saved takes the device off the server
// again, and leaves the old certificate as it was.
func TestSetupThatCantBeSavedLeaves(t *testing.T) {
	var srv *httptest.Server
	removed := 0
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + r.URL.Path {
		case "GET/ca.crt":
			pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
		case "POST/device/claim":
			io.WriteString(w, `{"id":"1","name":"Laptop","token":"own-token","wrappedKey":"`+wrappedFor(t)+`"}`)
		case "GET/device":
			io.WriteString(w, `{"id":"1","name":"Laptop"}`)
		case "DELETE/device":
			if r.Header.Get("Authorization") == "Bearer own-token" {
				removed++
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	dir := t.TempDir()
	codeFile := filepath.Join(dir, "code")
	os.WriteFile(codeFile, []byte(code(t, func(o map[string]any) { o["u"], o["c"] = srv.URL, b64(sum[:]) })), 0o600)
	os.WriteFile(filepath.Join(dir, "ca.crt"), []byte("old"), 0o644)
	// A folder where the settings go: they can't be written there.
	path := filepath.Join(dir, "config")
	os.Mkdir(path, 0o700)

	a := &app{stdout: io.Discard, stderr: io.Discard, config: path, now: func() time.Time { return time.Unix(1_700_000_000, 0) }}
	a.stdin, _ = os.Open(codeFile)
	defer a.stdin.Close()
	if err := a.setup(nil); err == nil || !strings.Contains(err.Error(), "couldn't save") {
		t.Errorf("setup: %v", err)
	}
	if removed != 1 {
		t.Errorf("the device was removed %d times", removed)
	}
	if ca, _ := os.ReadFile(filepath.Join(dir, "ca.crt")); string(ca) != "old" {
		t.Errorf("ca.crt is now %q", ca)
	}
	if aside, _ := filepath.Glob(filepath.Join(dir, ".ca.crt-*")); len(aside) != 0 {
		t.Errorf("left behind: %v", aside)
	}

	// The settings are saved, but the certificate can't take its place: the
	// old settings come back, and the new device leaves.
	removed = 0
	os.Remove(path)
	before := "CCOPY_URL=https://clips.example.com\nCCOPY_TOKEN=t\nCCOPY_KEY=39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA\n"
	os.WriteFile(path, []byte(before), 0o600)
	os.Remove(filepath.Join(dir, "ca.crt"))
	os.MkdirAll(filepath.Join(dir, "ca.crt", "in the way"), 0o700)
	a.stdin.Seek(0, io.SeekStart)
	if err := a.setup([]string{"--yes"}); err == nil || !strings.Contains(err.Error(), "couldn't save") {
		t.Errorf("setup: %v", err)
	}
	if saved, _ := os.ReadFile(path); string(saved) != before || removed != 1 {
		t.Errorf("%q, the device was removed %d times", saved, removed)
	}
}

// Without a home folder, the settings aren't looked for in the current one:
// commands that use them stop, the others still work.
func TestSettingsNeverInTheCurrentFolder(t *testing.T) {
	if _, err := os.Stat(unraidConfig); err == nil {
		t.Skip("this machine has Unraid's settings")
	}
	home := t.TempDir()
	for _, tc := range []struct {
		ccopy, xdg, home, want string
	}{
		{"", "", home, filepath.Join(home, ".config", "ccopy", "config")},
		{"", "relative", home, filepath.Join(home, ".config", "ccopy", "config")},
		{"", "/xdg", home, filepath.Join("/xdg", "ccopy", "config")},
		{"", "/xdg", "", filepath.Join("/xdg", "ccopy", "config")},
		{"my-config", "", "", "my-config"},
		{"", "", "", ""},
		{"", "relative", "", ""},
		{"", "", ".", ""},
		{"", "", "relative/home", ""},
	} {
		t.Setenv("CCOPY_CONFIG", tc.ccopy)
		t.Setenv("XDG_CONFIG_HOME", tc.xdg)
		t.Setenv("HOME", tc.home)
		if got, err := configPath(); got != tc.want || (err == nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), "set HOME, or CCOPY_CONFIG") {
			t.Errorf("%+v: %q, %v", tc, got, err)
		}
	}
	var out, errOut bytes.Buffer
	a := &app{stdout: &out, stderr: &errOut, configErr: errors.New("no home")}
	if code := a.run([]string{"pull"}); code != 1 || errOut.String() != "ccopy: no home\n" {
		t.Errorf("pull: exit %d, %s", code, errOut.String())
	}
	if code := a.run([]string{"version"}); code != 0 || out.String() != "ccopy "+version+"\n" {
		t.Errorf("version: exit %d, %q", code, out.String())
	}
}

// pipe is stdin with text piped in.
func pipe(t *testing.T, text string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.WriteString(text)
	w.Close()
	t.Cleanup(func() { r.Close() })
	return r
}

// push sends only text: a clip that isn't UTF-8 would replace the waiting one
// with one no device can open. One over the server's limit is told in words.
func TestPushSendsTextWithinTheLimit(t *testing.T) {
	sent := 0
	path := setUpOn(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method+r.URL.Path == "PUT/clip" {
			sent++
			answer(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "the clip is too large (max 1048576 bytes)", "limit": 1 << 20})
		}
	})
	var errOut bytes.Buffer
	a := &app{stdout: io.Discard, stderr: &errOut, config: path, now: time.Now}
	a.stdin = pipe(t, "\xff\xfe\xfd\xfc")
	if code := a.run([]string{"push"}); code != 1 || sent != 0 || errOut.String() != "ccopy: that isn't text: ccopy sends UTF-8 text. Nothing was sent\n" {
		t.Errorf("push of bytes that aren't text: exit %d, sent %d, %q", code, sent, errOut.String())
	}
	errOut.Reset()
	a.stdin = pipe(t, "hello")
	if code := a.run([]string{"push"}); code != 1 || sent != 1 || errOut.String() != "ccopy: this clip is too long for your server, which takes clips of up to about 150,000 words\n" {
		t.Errorf("push over the limit: exit %d, %q", code, errOut.String())
	}

	tooLong := func(cloud bool, body string) string {
		return (&client{host: "h", cloud: cloud}).failure(&http.Response{StatusCode: http.StatusRequestEntityTooLarge}, []byte(body)).Error()
	}
	if got := tooLong(true, `{"error":"x","limit":16384}`); got != "this clip is too long for your plan, which takes clips of up to about 2,500 words" {
		t.Errorf("on the Cloud: %q", got)
	}
	if got := tooLong(false, `<html>`); got != "h answered with HTTP 413" { // a proxy's, without the limit
		t.Errorf("without a limit: %q", got)
	}
}

// On the Cloud, a clip that doesn't open is about the password, not a secret.
func TestDecryptErrorOnTheCloud(t *testing.T) {
	s, _ := seal("hi", vectorKey, clipHeader{At: time.Now().UnixMilli(), From: "Phone", App: "android/0.5.0"})
	for cloud, want := range map[bool]string{
		true:  "the clip couldn't be decrypted: it was sent with a different key. If your password was reset, sign in again on the device that sent it",
		false: errDecrypt.Error(),
	} {
		_, err := (&client{key: make([]byte, 32), cloud: cloud}).open(&clip{IV: s.IV, Data: s.Data})
		if err == nil || err.Error() != want || !errors.Is(err, errDecrypt) {
			t.Errorf("cloud %v: %v", cloud, err)
		}
	}
}
