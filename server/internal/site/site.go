// Package site is crosscopypaste.com: the public website that ccopy-cloud
// serves next to the service (the designs are on the design canvas's Website
// page). Its pages are templates, so what they say about the plans (clip
// sizes in words, device counts) follows the plans' settings.
//
// Nothing on it tracks visitors, and nothing comes from anywhere else: the
// fonts and images are served from here, and a strict Content Security
// Policy allows no scripts at all (the hero's animation is CSS).
package site

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

const csp = "default-src 'none'; style-src 'self'; font-src 'self'; img-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// Plan is what the site says about a plan.
type Plan struct {
	ClipBytes int64
	Devices   int // 0: no limit
}

// Options configures the site.
type Options struct {
	// Plans returns the free and premium plans' current settings.
	Plans func() (free, premium Plan)
	// Price is Premium's one-time price, like "$4.99".
	Price string
	// SourceURL is where the code is, for "Source code" and download links.
	SourceURL string
	// Contact is the address for questions; without one, Contact links to
	// the project's issues.
	Contact string
	// Operator is who runs the service, like "Jane Doe, USA", for the privacy
	// policy and the terms. It's a setting so that it isn't in the code;
	// without one they show a gap to fill.
	Operator string
	// TTL is how long a clip waits for another device, for the home page
	// and the privacy policy. Without one, 10 minutes.
	TTL  time.Duration
	Logf func(format string, args ...any)
}

// Pages are the paths the site answers, for the server's router.
var Pages = pagePaths()

func pagePaths() []string {
	out := []string{"/", "/download", "/privacy", "/terms", "/credits", "/guides"}
	for _, g := range guideList {
		out = append(out, "/guides/"+g.Slug)
	}
	return out
}

// AppsVersion is the latest release of the apps, for the Download page
// (scripts/bump-version.sh sets it).
const AppsVersion = "0.3.0"

// notFound is the page for addresses that don't exist.
const notFound = "404"

type Site struct {
	opts   Options
	live   atomic.Pointer[Live]
	pages  map[string]*template.Template
	guides []Guide
	static fs.FS
}

// Live is what can change while the site runs (internal/settings).
type Live struct {
	Price, Contact, Operator string
	TTL                      time.Duration
}

// SetLive changes what the pages say from now on.
func (s *Site) SetLive(l Live) { s.live.Store(&l) }

func New(opts Options) (*Site, error) {
	funcs := template.FuncMap{
		"icon":      icon,
		"logo":      logo,
		"emptyPage": func() template.HTML { return emptyPage },
		"hero":      hero,
		"words":     DescribeClipSize,
		"credits":   func() []CreditGroup { return Credits },
		"asset":     asset,
	}
	guides, err := loadGuides(opts.SourceURL)
	if err != nil {
		return nil, err
	}
	s := &Site{opts: opts, pages: map[string]*template.Template{}, guides: guides}
	s.SetLive(Live{Price: opts.Price, Contact: opts.Contact, Operator: opts.Operator, TTL: opts.TTL})
	for path, file := range map[string]string{"/": "home.html", "/download": "download.html", "/privacy": "privacy.html", "/terms": "terms.html", "/credits": "credits.html", "/guides": "guides.html", "/guides/": "guide.html", notFound: "notfound.html"} {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFiles, "templates/layout.html", "templates/parts.html", "templates/"+file)
		if err != nil {
			return nil, err
		}
		s.pages[path] = t
	}
	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return nil, err
	}
	s.static = sub
	return s, nil
}

// pageData is what the templates see.
type pageData struct {
	Path      string
	Free      Plan
	Premium   Plan
	Price     string
	SourceURL string
	Contact   string
	Operator  string
	ClipWait  string // how long a clip waits, like "10 minutes"
	Year      int
	Version   string  // of the apps
	Guides    []Guide // every guide
	Guide     *Guide  // the one shown
}

func (s *Site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	switch r.URL.Path {
	case "/robots.txt":
		h.Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("User-agent: *\nAllow: /\nDisallow: /api/\n"))
		return
	case "/.well-known/assetlinks.json":
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "public, max-age=3600")
		w.Write(assetLinks)
		return
	case "/favicon.ico":
		http.Redirect(w, r, "/site/favicon.svg", http.StatusMovedPermanently)
		return
	}
	if name, ok := strings.CutPrefix(r.URL.Path, "/site/"); ok {
		s.serveStatic(w, r, name)
		return
	}
	page, guide := r.URL.Path, (*Guide)(nil)
	if slug, ok := strings.CutPrefix(page, "/guides/"); ok {
		page = ""
		for i := range s.guides {
			if s.guides[i].Slug == slug {
				page, guide = "/guides/", &s.guides[i]
			}
		}
	}
	status, cache := http.StatusOK, "public, max-age=300"
	t := s.pages[page]
	if t == nil || page == notFound {
		t, status, cache = s.pages[notFound], http.StatusNotFound, "no-store"
	}
	free, premium := s.opts.Plans()
	live := s.live.Load()
	data := pageData{Path: r.URL.Path, Free: free, Premium: premium, Price: live.Price, SourceURL: s.opts.SourceURL, Contact: live.Contact, Operator: live.Operator,
		ClipWait: DescribeWait(live.TTL), Year: time.Now().Year(), Version: AppsVersion, Guides: s.guides, Guide: guide}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		s.opts.Logf("error: the %s page: %v", r.URL.Path, err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Security-Policy", csp)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", cache)
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func (s *Site) serveStatic(w http.ResponseWriter, r *http.Request, name string) {
	if !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	if info, err := fs.Stat(s.static, name); err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	if v := r.URL.Query().Get("v"); v != "" && v == assetHash(name) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	http.ServeFileFS(w, r, s.static, name)
}

// asset is a static file's address, which changes when the file does.
func asset(name string) string {
	return "/site/" + name + "?v=" + assetHash(name)
}

func assetHash(name string) string {
	b, err := staticFiles.ReadFile("static/" + name)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:6])
}
