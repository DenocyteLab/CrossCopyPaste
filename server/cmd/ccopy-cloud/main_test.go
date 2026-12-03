package main

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigDefaults(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"CCOPY_DOMAINS": " CrossCopyPaste.com., www.crosscopypaste.com ", "CCOPY_MAIL": "log"}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.Domains, []string{"crosscopypaste.com", "www.crosscopypaste.com"}) || c.Site != "https://crosscopypaste.com" ||
		c.HTTPSAddr != ":443" || c.HTTPAddr != ":80" || c.DataDir != "/var/lib/ccopy-cloud" || c.TTL != 10*time.Minute ||
		c.ClipBudget != 512<<20 || c.MailFrom != "Cross Copy Paste <no-reply@crosscopypaste.com>" || c.SMTPAddr != "" ||
		c.PasskeyRPID != "crosscopypaste.com" || !slices.Equal(c.PasskeyOrigins, []string{"https://crosscopypaste.com", "https://www.crosscopypaste.com"}) {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestConfigOverrides(t *testing.T) {
	pass := filepath.Join(t.TempDir(), "smtp")
	os.WriteFile(pass, []byte("s3cret\n"), 0o600)
	c, err := loadConfig(env(map[string]string{
		"CCOPY_DOMAINS": "crosscopypaste.com", "CCOPY_SITE": "https://example.test", "CCOPY_HTTP_ADDR": "off", "CCOPY_HTTPS_ADDR": ":8443",
		"CCOPY_TTL": "5m", "CCOPY_CLIP_BUDGET": "2097152", "CCOPY_SMTP_ADDR": "email-smtp.eu-central-1.amazonaws.com:587",
		"CCOPY_SMTP_USERNAME": "AKIA", "CCOPY_SMTP_PASSWORD_FILE": pass, "CCOPY_TLS_CERT": "a.crt", "CCOPY_TLS_KEY": "a.key", "CCOPY_OPERATOR": " Jane Doe, USA ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Site != "https://example.test" || c.HTTPAddr != "" || c.HTTPSAddr != ":8443" || c.TTL != 5*time.Minute || c.ClipBudget != 2<<20 ||
		c.SMTPPass != "s3cret" || c.Operator != "Jane Doe, USA" || c.TLSCert != "a.crt" || !slices.Equal(c.PasskeyOrigins, []string{"https://crosscopypaste.com:8443"}) {
		t.Fatalf("overrides: %+v", c)
	}
	c, err = loadConfig(env(map[string]string{"CCOPY_DOMAINS": "app.crosscopypaste.com", "CCOPY_MAIL": "log", "CCOPY_PASSKEY_RP_ID": "crosscopypaste.com",
		"CCOPY_PASSKEY_ORIGINS": "android:apk-key-hash:abc"}))
	if err != nil || c.PasskeyRPID != "crosscopypaste.com" || !slices.Equal(c.PasskeyOrigins, []string{"https://app.crosscopypaste.com", "android:apk-key-hash:abc"}) {
		t.Fatalf("passkeys: %+v %v", c, err)
	}
}

func TestConfigErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		env  map[string]string
		want string
	}{
		"no domains":     {map[string]string{}, "CCOPY_DOMAINS is needed"},
		"half a cert":    {map[string]string{"CCOPY_DOMAINS": "a.com", "CCOPY_TLS_CERT": "a.crt"}, "go together"},
		"bad ttl":        {map[string]string{"CCOPY_DOMAINS": "a.com", "CCOPY_TTL": "soon"}, "CCOPY_TTL"},
		"tiny budget":    {map[string]string{"CCOPY_DOMAINS": "a.com", "CCOPY_CLIP_BUDGET": "10"}, "CCOPY_CLIP_BUDGET"},
		"no smtp":        {map[string]string{"CCOPY_DOMAINS": "a.com"}, "CCOPY_SMTP_ADDR is needed"},
		"smtp, no login": {map[string]string{"CCOPY_DOMAINS": "a.com", "CCOPY_SMTP_ADDR": "x:587"}, "CCOPY_SMTP_USERNAME"},
		"passkey domain": {map[string]string{"CCOPY_DOMAINS": "a.com", "CCOPY_PASSKEY_RP_ID": "b.com"}, "CCOPY_PASSKEY_RP_ID"},
	} {
		if _, err := loadConfig(env(tc.env)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOnlyDomains(t *testing.T) {
	domains := []string{"crosscopypaste.com", "www.crosscopypaste.com"}
	h := onlyDomains(domains, "https://crosscopypaste.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for _, c := range []struct {
		host     string
		code     int
		hsts     bool
		location string
	}{
		{"crosscopypaste.com", 200, true, ""},
		{"CrossCopyPaste.com:443", 200, true, ""},
		{"www.crosscopypaste.com", 308, true, "https://crosscopypaste.com/a?b=c"},
		{"127.0.0.1:443", 200, false, ""},
		{"localhost:8444", 200, false, ""},
		{"evil.example", 421, false, ""},
	} {
		r := httptest.NewRequest("POST", "/a?b=c", nil)
		r.Host = c.host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.code || (w.Header().Get("Strict-Transport-Security") != "") != c.hsts || w.Header().Get("Location") != c.location {
			t.Errorf("%s: %d %v, want %+v", c.host, w.Code, w.Header(), c)
		}
	}
	// A site at www: the bare name goes there, and www doesn't go round in circles.
	h = onlyDomains(domains, "https://www.crosscopypaste.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for host, want := range map[string]int{"www.crosscopypaste.com": 200, "crosscopypaste.com": 308} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("a www site, %s: %d", host, w.Code)
		}
	}
}

// Each domain's certificate is asked for at the start, once if it works.
func TestGetCertificates(t *testing.T) {
	asked := make(chan string, 10)
	getCertificates(t.Context(), []string{"crosscopypaste.com", "www.crosscopypaste.com"}, func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
		asked <- h.ServerName
		return &tls.Certificate{}, nil
	})
	got := []string{<-asked, <-asked}
	slices.Sort(got)
	if !slices.Equal(got, []string{"crosscopypaste.com", "www.crosscopypaste.com"}) {
		t.Fatal(got)
	}
	select {
	case d := <-asked:
		t.Fatalf("asked again for %s", d)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRoutes(t *testing.T) {
	tag := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(name)) })
	}
	h := routes(tag("site"), tag("app"))
	for path, want := range map[string]string{
		"/": "site", "/download": "site", "/privacy": "site", "/terms": "site", "/site/site.css": "site", "/robots.txt": "site", "/.well-known/assetlinks.json": "site",
		"/login": "app", "/api/status": "app", "/clip": "app", "/device": "app", "/join": "app", "/main-ABC.js": "app",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Body.String() != want {
			t.Errorf("%s went to %s, want %s", path, w.Body.String(), want)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/api/login/start", nil))
	if w.Body.String() != "app" {
		t.Errorf("POST /api/login/start went to %s", w.Body.String())
	}
}

func TestRedirectToHTTPS(t *testing.T) {
	r := httptest.NewRequest("GET", "/login?x=1", nil)
	r.Host = "crosscopypaste.com:80"
	w := httptest.NewRecorder()
	redirectToHTTPS(w, r)
	if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "https://crosscopypaste.com/login?x=1" {
		t.Fatalf("%d %s", w.Code, w.Header().Get("Location"))
	}
}
