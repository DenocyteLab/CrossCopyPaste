package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// Someone who opens a page that doesn't exist gets a page saying so: the web
// app's, or (outside the web app, on the Cloud) the website's.
func TestNotFoundPage(t *testing.T) {
	files := fstest.MapFS{"index.html": {Data: []byte("<html>the web app</html>")}}
	ui := New(files, nil)
	get := func(path string) (int, string) {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
		w := httptest.NewRecorder()
		ui.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, p := range []string{"/nope", "/app/nope"} {
		if code, body := get(p); code != http.StatusNotFound || !strings.Contains(body, "the web app") {
			t.Errorf("%s: %d %q", p, code, body)
		}
	}
	ui = New(files, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "the website", http.StatusNotFound) }))
	for p, want := range map[string]string{"/nope": "the website", "/nope/app": "the website", "/app/nope": "the web app", "/login/extra": "the web app"} {
		if code, body := get(p); code != http.StatusNotFound || !strings.Contains(body, want) {
			t.Errorf("%s: %d %q, want %s", p, code, body, want)
		}
	}
}
