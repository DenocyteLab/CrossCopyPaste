package relay

// Apps too old for the server. Each kind of app, by the name in its
// X-Ccopy-App ("android/0.4.0" is an Android app), can have an oldest version
// the server still accepts (Live.MinApps). An older one gets 426 Upgrade
// Required, {"error", "update": true, "min"}, on everything but the status, and
// tells its person to update, rather than failing in a way nobody can follow.
// GET /api/status says the minimums, and the API's version (Protocol).

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"crosscopypaste/server/internal/httpapi"
)

// Protocol is the version of the API this server speaks (docs/protocol.md).
// It changes only when the API does in a way older apps can't follow; then
// MinApps retires them.
const Protocol = 1

// AppKinds are the apps' names in X-Ccopy-App.
var AppKinds = []string{"android", "ios", "macos", "windows", "cli"}

// ParseMinApps reads the oldest app versions the server accepts, like
// "android=0.4.0, windows=0.4.1" ("" for none).
func ParseMinApps(s string) (map[string]string, error) {
	out := map[string]string{}
	for item := range strings.SplitSeq(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		kind, version, ok := strings.Cut(item, "=")
		kind, version = strings.TrimSpace(kind), strings.TrimSpace(version)
		known := false
		for _, k := range AppKinds {
			known = known || k == kind
		}
		if !ok || !known || !isVersion(version) {
			return nil, fmt.Errorf("%q: give each as app=version, like android=0.4.0, with the apps %s", item, strings.Join(AppKinds, ", "))
		}
		out[kind] = version
	}
	return out, nil
}

// isVersion reports whether v is like 0.4.0: numbers and dots.
func isVersion(v string) bool {
	for p := range strings.SplitSeq(v, ".") {
		if _, err := strconv.Atoi(p); err != nil || p == "" {
			return false
		}
	}
	return v != ""
}

// UpdatedApps are the apps whose update notices go by GET /api/status's
// "apps". The iPhone app isn't one: the App Store updates it.
var UpdatedApps = []string{"android", "macos", "windows", "cli"}

// newestApps is "apps" in GET /api/status: the newest version of each app, for
// its update notice. A server of your own says its own version (release
// images say it as the tag, v0.5.9), as it and the apps are released
// together; only for the apps its release has (`apps`, like "windows,macos";
// "" for all). A build with no release version (a test, a build from source,
// the :edge image) says nothing. The Cloud says the release its website offers
// instead (its Accounts' Status).
func newestApps(version, apps string) map[string]string {
	version = strings.TrimPrefix(version, "v")
	if len(strings.Split(version, ".")) != 3 || !isVersion(version) {
		return nil
	}
	has := map[string]bool{}
	for kind := range strings.SplitSeq(apps, ",") {
		if kind = strings.TrimSpace(kind); kind != "" {
			has[kind] = true
		}
	}
	out := map[string]string{}
	for _, kind := range UpdatedApps {
		if len(has) == 0 || has[kind] {
			out[kind] = version
		}
	}
	return out
}

// olderThan reports whether version v comes before min. A part that isn't a
// number counts as 0; a version with fewer parts is padded with zeros.
func olderThan(v, min string) bool {
	a, b := strings.Split(v, "."), strings.Split(min, ".")
	for i := range max(len(a), len(b)) {
		var x, y int
		if i < len(a) {
			x, _ = strconv.Atoi(a[i])
		}
		if i < len(b) {
			y, _ = strconv.Atoi(b[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// tooOld turns away an app older than its kind's minimum, except on the
// status (which says what the minimums are) and the health check. An app of
// that kind that doesn't say its version is turned away too: only apps from
// before the gate don't. Browsers, and kinds with no minimum, go through.
func (s *Server) tooOld(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind, version, _ := strings.Cut(httpapi.CleanApp(r.Header.Get("X-Ccopy-App")), "/")
		min := s.cur().MinApps[kind]
		if min == "" || r.URL.Path == "/api/status" || r.URL.Path == "/healthz" || (version != "" && !olderThan(version, min)) {
			next.ServeHTTP(w, r)
			return
		}
		httpapi.WriteJSON(w, http.StatusUpgradeRequired, map[string]any{
			"error":  fmt.Sprintf("this version of Cross Copy Paste is too old for the server: update it (to %s or newer)", min),
			"update": true,
			"min":    min,
		})
	})
}

// cur is what SetLive last set.
func (s *Server) cur() Live {
	if l := s.live.Load(); l != nil {
		return *l
	}
	return Live{}
}
