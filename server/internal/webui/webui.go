// Package webui serves the web app: the Angular build in web/ (made by webui/, see its README),
// embedded in the binary. The page gets a strict Content Security Policy with
// a fresh nonce for the styles Angular adds at run time; scripts may only come
// from the server itself.
package webui

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"

	"crosscopypaste/server/internal/httpapi"
)

//go:embed all:web
var webFiles embed.FS

// NoncePlaceholder is in index.html where each page load gets its nonce.
const NoncePlaceholder = "CCOPY_CSP_NONCE"

// Scripts come only from the server, plus the page's one inline script with
// this load's nonce: the import map that pins lazy chunks' hashes. And
// 'wasm-unsafe-eval' lets the page compile WebAssembly (Argon2id, for Cloud
// passwords); it doesn't allow eval or any script from elsewhere.
const cspTemplate = "default-src 'none'; script-src 'self' 'nonce-%[1]s' 'wasm-unsafe-eval'; style-src 'self' 'nonce-%[1]s'; font-src 'self'; " +
	"img-src 'self'; connect-src 'self'; manifest-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// PageRoutes are the page's own routes; everything else is a file or a 404.
var PageRoutes = map[string]bool{"/": true, "/login": true, "/setup": true, "/guide": true, "/join": true,
	"/app": true, "/signup": true, "/reset": true, "/account": true, "/unlock": true, "/approve": true, "/suspended": true, "/confirm-email": true} // the last eight: Cloud

// Build output with a content hash in its name never changes, so it can be
// cached for good (e.g. main-K3J2LQ7X.js, media/inter-latin-wght-normal-ABCD1234.woff2,
// and the lazy chunks' chunk-uWu-LugF.js).
var hashedAsset = regexp.MustCompile(`(-[A-Z0-9]{8}|(^|/)chunk-[A-Za-z0-9_-]{8})\.[a-z0-9]+$`)

// Handler serves the web app's files and pages.
type Handler struct {
	files fs.FS
	index []byte // nil if this binary was built without the web UI
	// What answers a page that doesn't exist, outside the web app (the Cloud's
	// website); nil: the web app says so itself.
	notFound http.Handler
}

// New serves the build in files. notFound answers pages that don't exist,
// outside the web app (the Cloud's website); nil: the web app says so itself.
func New(files fs.FS, notFound http.Handler) *Handler {
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		index = nil
	}
	return &Handler{files: files, index: index, notFound: notFound}
}

// Embedded serves the build this binary carries (see New).
func Embedded(notFound http.Handler) *Handler {
	sub, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err)
	}
	return New(sub, notFound)
}

// Built reports whether there's a web app to serve: a binary built without
// it answers its pages with a note.
func (u *Handler) Built() bool { return u.index != nil }

func (u *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if PageRoutes[r.URL.Path] {
		u.servePage(w, http.StatusOK)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if !fs.ValidPath(name) || name == "index.html" || strings.HasPrefix(path.Base(name), ".") {
		u.missing(w, r)
		return
	}
	info, err := fs.Stat(u.files, name)
	if err != nil || info.IsDir() {
		u.missing(w, r)
		return
	}
	if hashedAsset.MatchString(name) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	http.ServeFileFS(w, r, u.files, name)
}

// missing answers for what doesn't exist: with a page for someone who opened
// it in a browser, and with a line of text for scripts and programs.
func (u *Handler) missing(w http.ResponseWriter, r *http.Request) {
	section, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	switch {
	case !strings.Contains(r.Header.Get("Accept"), "text/html") || u.index == nil:
		http.NotFound(w, r)
	case u.notFound != nil && !PageRoutes["/"+section]:
		u.notFound.ServeHTTP(w, r)
	default:
		u.servePage(w, http.StatusNotFound)
	}
}

func (u *Handler) servePage(w http.ResponseWriter, status int) {
	h := w.Header()
	if u.index == nil {
		h.Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintln(w, "This server was built without its web UI. Build webui/ first (see its README), or use the published image.")
		return
	}
	nonce := httpapi.RandomBase64URL(16)
	page := bytes.ReplaceAll(u.index, []byte(NoncePlaceholder), []byte(nonce))
	h.Set("Content-Security-Policy", fmt.Sprintf(cspTemplate, nonce))
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(page)
}
