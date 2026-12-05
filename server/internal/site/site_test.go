package site

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func newTestSite(t *testing.T, free, premium Plan) *Site {
	t.Helper()
	s, err := New(Options{
		Plans:     func() (Plan, Plan) { return free, premium },
		Price:     "$4.99",
		SourceURL: "https://github.com/example/ccopy",
		Logf:      t.Logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(t *testing.T, h http.Handler, path string) (*http.Response, string) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	body, _ := io.ReadAll(w.Result().Body)
	return w.Result(), string(body)
}

func TestPages(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 16 << 10, Devices: 3}, Plan{ClipBytes: 1 << 20, Devices: 24})
	for _, path := range Pages {
		resp, body := get(t, s, path)
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		// The strict policy allows no scripts and no inline styles, so the
		// pages must have none.
		if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'none'") {
			t.Fatalf("%s: CSP %q", path, resp.Header.Get("Content-Security-Policy"))
		}
		if regexp.MustCompile(`(?i)<script|\sstyle=|\son[a-z]+=`).MatchString(body) {
			t.Fatalf("%s has a script, an inline style or an event handler", path)
		}
		if strings.Contains(body, "fonts.googleapis") || strings.Contains(body, "{{") {
			t.Fatalf("%s: an outside font, or a template left unfilled", path)
		}
	}
	_, home := get(t, s, "/")
	for _, want := range []string{
		"Clips up to about 2,500 words (around 5 pages)", "Clips up to about 150,000 words (a whole novel)",
		"3 devices", "24 devices", "one-time payment of $4.99, no subscription", "One-time payment", "No subscription",
		`class="stage"`, "Wi-Fi password: orange-river-42", `class="pair p4"`,
	} {
		if !strings.Contains(home, want) {
			t.Errorf("the home page lacks %q", want)
		}
	}
	for _, unwanted := range []string{" KB", " MB", "Everything in Free", "Buy here or in the app"} {
		if strings.Contains(home, unwanted) {
			t.Errorf("the home page says %q", unwanted)
		}
	}
	// No Apple-to-Apple pair in the hero.
	apple := map[string]bool{"iphone": true, "ipad": true, "macbook": true}
	for _, p := range pairs {
		if apple[p.Back] && apple[p.Front] {
			t.Errorf("an Apple-to-Apple pair: %+v", p)
		}
	}
}

// The guides are docs/*.md: run "go generate ./internal/site" after changing them.
func TestGuidesAreTheDocs(t *testing.T) {
	for _, g := range guideList {
		want, err := os.ReadFile("../../../docs/" + g.file + ".md")
		if err != nil {
			t.Skip("the docs aren't here")
		}
		if got, _ := guideFiles.ReadFile("guides/" + g.file + ".md"); !bytes.Equal(got, want) {
			t.Errorf("guides/%s.md isn't docs/%[1]s.md", g.file)
		}
	}
}

func TestGuides(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 16 << 10, Devices: 3}, Plan{ClipBytes: 1 << 20, Devices: 24})
	_, list := get(t, s, "/guides")
	for _, g := range s.guides {
		if !strings.Contains(list, `href="/guides/`+g.Slug+`"`) {
			t.Errorf("the list lacks %s", g.Slug)
		}
		resp, body := get(t, s, "/guides/"+g.Slug)
		if resp.StatusCode != 200 || len(g.Sections) < 3 {
			t.Errorf("%s: %d, sections %v", g.Slug, resp.StatusCode, g.Sections)
		}
		for _, sec := range g.Sections {
			if strings.Count(body, `id="`+sec.ID+`"`) != 1 {
				t.Errorf("%s: no heading %s", g.Slug, sec.ID)
			}
		}
		// Every link to another guide is to one that's there, and to its heading.
		for _, m := range regexp.MustCompile(`href="/guides/([a-z-]+)(?:#([^"]*))?"`).FindAllStringSubmatch(body, -1) {
			r, target := get(t, s, "/guides/"+m[1])
			if r.StatusCode != 200 || (m[2] != "" && !strings.Contains(target, `id="`+m[2]+`"`)) {
				t.Errorf("%s links to %s", g.Slug, m[0])
			}
		}
		article := body[strings.Index(body, "<article>"):strings.Index(body, "</article>")]
		for _, bad := range []string{"Build from source", ">Development<", "<img", `.md"`, `href="../`, "<h1>Windows</h1>\n<h1", "{{"} {
			if strings.Contains(article, bad) {
				t.Errorf("%s has %q", g.Slug, bad)
			}
		}
	}
	for path, want := range map[string]int{"/guides/nope": 404, "/guides/": 404, "/guides/../privacy": 404} {
		resp, body := get(t, s, path)
		if resp.StatusCode != want || !strings.Contains(body, "nothing to paste here") || resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d, %s", path, resp.StatusCode, resp.Header.Get("Cache-Control"))
		}
	}
}

// Downloads come from GitHub; guides from here.
func TestDownloadLinks(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 16 << 10, Devices: 3}, Plan{ClipBytes: 1 << 20, Devices: 24})
	_, body := get(t, s, "/download")
	for _, want := range []string{"CrossCopyPaste.apk", "CrossCopyPaste-Setup.exe", "crosscopypaste.exe", "SHA256SUMS.txt"} {
		if !strings.Contains(body, `href="https://github.com/example/ccopy/releases/latest/download/`+want+`"`) {
			t.Errorf("no link to %s", want)
		}
	}
	if !strings.Contains(body, "Version "+AppsVersion) || !strings.Contains(body, `href="/guides/linux"`) {
		t.Error("no version, or no link to the Linux guide")
	}
	for _, path := range Pages {
		if _, body := get(t, s, path); strings.Contains(body, "/blob/master/docs/") {
			t.Errorf("%s sends people to GitHub for a guide", path)
		}
	}
}

// Everything used is credited, with the links and words its license asks for.
func TestCredits(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 16 << 10, Devices: 3}, Plan{ClipBytes: 1 << 20, Devices: 24})
	_, body := get(t, s, "/credits")
	for _, want := range []string{
		`<a href="https://fonts.google.com/icons">Material Symbols</a><span>Google: icons in the Android app</span>`,
		`<a href="https://slint.dev">Slint</a>`, `GPL 3.0`, `href="/site/licenses.txt"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s", want)
		}
	}
	ids := map[string]bool{}
	for _, g := range Credits {
		if ids[g.ID] || g.ID == "" || len(g.Credits) == 0 && g.Note == "" {
			t.Errorf("group %+v", g)
		}
		ids[g.ID] = true
		for _, c := range g.Credits {
			if c.Name == "" || c.By == "" || c.License == "" || !strings.HasPrefix(c.URL, "https://") {
				t.Errorf("credit %+v", c)
			}
		}
	}
	for _, path := range Pages {
		if _, body := get(t, s, path); !strings.Contains(body, `<a href="/credits">Credits</a>`) {
			t.Errorf("%s doesn't link to the credits", path)
		}
	}
	for _, f := range []string{"/site/licenses.txt"} {
		if resp, body := get(t, s, f); resp.StatusCode != 200 || len(body) < 1000 {
			t.Errorf("%s: %d, %d bytes", f, resp.StatusCode, len(body))
		}
	}
}

// The stylesheet's address changes with it, and then it can be kept for good.
func TestAssetsAreVersioned(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 16 << 10, Devices: 3}, Plan{ClipBytes: 1 << 20, Devices: 24})
	_, home := get(t, s, "/")
	m := regexp.MustCompile(`href="(/site/site\.css\?v=[0-9a-f]{12})"`).FindStringSubmatch(home)
	if m == nil {
		t.Fatal("the stylesheet has no version")
	}
	for path, want := range map[string]string{m[1]: "immutable", "/site/site.css": "max-age=3600", "/site/site.css?v=old": "max-age=3600"} {
		if resp, _ := get(t, s, path); resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), want) {
			t.Errorf("%s: %d %s", path, resp.StatusCode, resp.Header.Get("Cache-Control"))
		}
	}
}

// The legal pages name whoever runs the service, which is a setting; without
// it there's a gap to fill, and it's the only one.
func TestOperator(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 16 << 10, Devices: 3}, Plan{ClipBytes: 1 << 20, Devices: 24})
	for _, path := range []string{"/privacy", "/terms"} {
		if _, body := get(t, s, path); strings.Count(body, "<mark>") != 1 || !strings.Contains(body, "<mark>[who runs the service]</mark>") {
			t.Errorf("%s: no gap for the operator, or others too", path)
		}
	}
	s.SetLive(Live{Price: s.opts.Price, Operator: "Jane <Doe>, USA"}) // a setting changed while it runs
	for _, path := range []string{"/privacy", "/terms"} {
		if _, body := get(t, s, path); strings.Contains(body, "<mark>") || !strings.Contains(body, "Jane &lt;Doe&gt;, USA") {
			t.Errorf("%s: the operator isn't named", path)
		}
	}
}

// The home page and the privacy policy say how long clips wait, as set.
func TestPagesSayTheWaitTime(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 16 << 10, Devices: 3}, Plan{ClipBytes: 1 << 20, Devices: 24})
	check := func(home, privacy string) {
		t.Helper()
		if _, body := get(t, s, "/"); !strings.Contains(body, home) {
			t.Errorf("the home page doesn't say %q", home)
		}
		if _, body := get(t, s, "/privacy"); !strings.Contains(body, privacy) {
			t.Errorf("the privacy policy doesn't say %q", privacy)
		}
	}
	check("gone after 10 minutes", "for up to 10 minutes")
	s.SetLive(Live{Price: s.opts.Price, TTL: 2 * time.Hour})
	check("gone after 2 hours", "for up to 2 hours")
	for d, want := range map[time.Duration]string{time.Minute: "1 minute", 90 * time.Second: "90 seconds", 24 * time.Hour: "24 hours", 30 * time.Second: "30 seconds"} {
		if got := DescribeWait(d); got != want {
			t.Errorf("%v: %q, not %q", d, got, want)
		}
	}
}

// What the pages say about the plans follows their settings.
func TestPagesFollowThePlans(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 32 << 10, Devices: 5}, Plan{ClipBytes: 2 << 20, Devices: 0})
	_, home := get(t, s, "/")
	for _, want := range []string{"about 5,000 words (around 10 pages)", "5 devices", "about 300,000 words (several novels)", "Any number of devices", "Free for 5 devices"} {
		if !strings.Contains(home, want) {
			t.Errorf("the home page lacks %q", want)
		}
	}
}

func TestStaticAndOthers(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 16 << 10, Devices: 3}, Plan{ClipBytes: 1 << 20, Devices: 24})
	for path, want := range map[string]string{
		"/site/site.css": "text/css", "/site/fonts/inter-latin-wght-normal.woff2": "font/woff2", "/site/favicon.svg": "image/svg+xml",
		"/robots.txt": "text/plain",
	} {
		resp, _ := get(t, s, path)
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), want) {
			t.Errorf("%s: %d %s", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	for _, path := range []string{"/nope", "/site/", "/site/../site.go", "/site/nope.css"} {
		if resp, _ := get(t, s, path); resp.StatusCode != 404 {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", w.Code)
	}
}

// The Android app may use the site's passkeys: Android asks the site, and the
// server knows the app by the same certificate.
func TestAndroidPasskeys(t *testing.T) {
	s := newTestSite(t, Plan{ClipBytes: 16 << 10, Devices: 3}, Plan{ClipBytes: 1 << 20, Devices: 24})
	resp, body := get(t, s, "/.well-known/assetlinks.json")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var links []struct {
		Relation []string
		Target   struct {
			Namespace string
			Package   string   `json:"package_name"`
			Certs     []string `json:"sha256_cert_fingerprints"`
		}
	}
	if err := json.Unmarshal([]byte(body), &links); err != nil || len(links) != 1 {
		t.Fatal(err, body)
	}
	l := links[0]
	if !slices.Contains(l.Relation, "delegate_permission/common.get_login_creds") || l.Target.Namespace != "android_app" || l.Target.Package != "com.crosscopypaste" || len(l.Target.Certs) == 0 {
		t.Fatalf("%+v", l)
	}
	want := "android:apk-key-hash:7VuMLi-Z7Y4Vz2DlDAs4blU_1QELDXHQ3b6u5I8z6gg"
	got := AndroidOrigins()
	if len(got) != len(l.Target.Certs) || got[0] != want {
		t.Fatalf("%q, want %q", got, want)
	}
	for i, c := range l.Target.Certs {
		if slices.Contains(l.Target.Certs[:i], c) || slices.Contains(got[:i], got[i]) {
			t.Errorf("%s is there twice", c)
		}
	}
}
