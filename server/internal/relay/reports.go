package relay

// Problem reports: when something goes wrong in an app, it can say what kind
// of problem it was, with the app, its version and the system it runs on.
// Never anything that was copied. Each report is one problem line in the log
// (problems.go). An account can turn reports off for all its devices (on the
// Cloud, on the Account page): then the apps don't send them, and the server
// ignores any that come anyway.

import (
	"net/http"
	"strings"
	"time"
	"unicode"

	"crosscopypaste/server/internal/db"
	"crosscopypaste/server/internal/passkey"
)

// reportKinds are the problems apps report.
var reportKinds = map[string]bool{
	"decrypt-failed":   true, // a clip couldn't be decrypted
	"offline":          true, // the server couldn't be reached for a while (sent once it can)
	"clipboard-failed": true, // the clipboard couldn't be read or written
}

// reportsPerHour is how many reports a device may send in an hour.
const reportsPerHour = 10

// deviceReport is an app's report: {"kind", "os", "count"} → 204.
func (s *Server) deviceReport(w http.ResponseWriter, r *http.Request, d db.Device) {
	s.report(w, r, d.AccountID, d.ID, cleanApp(r.Header.Get("X-Ccopy-App")), "")
}

// apiReport is the web app's report: the browser stands in for the system.
func (s *Server) apiReport(w http.ResponseWriter, r *http.Request, acct string) {
	s.report(w, r, acct, "web", "web", passkey.Browser(r.UserAgent()))
}

func (s *Server) report(w http.ResponseWriter, r *http.Request, account, device, app, system string) {
	var req struct {
		Kind  string `json:"kind"`
		OS    string `json:"os"`    // like "Android 15"
		Count int    `json:"count"` // how many times since the last report (0 means once)
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !reportKinds[req.Kind] {
		apiError(w, http.StatusBadRequest, "that isn't a kind of problem the server knows")
		return
	}
	if system == "" {
		system = cleanOS(req.OS)
	}
	count := min(max(req.Count, 1), 1000)
	if !s.limits.allow("report:"+account+":"+device, reportsPerHour, time.Hour) {
		tooManyRequests(w, time.Hour)
		return
	}
	acct, err := s.db.Account(account)
	if err != nil {
		s.internalError(w, err)
		return
	}
	if acct.Reports {
		s.problem("app-report", "kind", req.Kind, "account", account, "device", device, "app", app, "os", system, "count", count)
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiSetReports turns the account's problem reports on or off: {"on"} → 204.
func (s *Server) apiSetReports(w http.ResponseWriter, r *http.Request, acct string) {
	var req struct {
		On *bool `json:"on"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.On == nil {
		apiError(w, http.StatusBadRequest, `send {"on": true} or {"on": false}`)
		return
	}
	if err := s.db.SetReports(acct, *req.On); err != nil {
		s.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cleanOS is what an app says about its system, if it's short and plain:
// "Android 15", "Windows 11", "macOS 26.1". Anything else is dropped.
func cleanOS(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 60 || strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return ""
	}
	return s
}
