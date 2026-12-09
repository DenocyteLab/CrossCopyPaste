package relay

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"crosscopypaste/server/internal/store"
)

// stubAccounts is a kind of account with no rules of its own, for the
// relay's own tests. (Each real kind tests the relay with itself plugged in:
// internal/owner, and the Cloud's.)
type stubAccounts struct{}

func (stubAccounts) Attach(*Server) error                                  { return nil }
func (stubAccounts) Policy() Policy                                        { return Policy{Mode: "self-hosted"} }
func (stubAccounts) Routes(_, _ *http.ServeMux)                            {}
func (stubAccounts) Status(*http.Request, map[string]any, string)          {}
func (stubAccounts) DeviceInfo(store.Device, map[string]any)               {}
func (stubAccounts) Plan(string) Plan                                      { return Plan{Name: "test", Limits: Limits{ClipBytes: 1024}} }
func (stubAccounts) Allowed(string) error                                  { return nil }
func (stubAccounts) SignedIn(*http.Request, store.Account, string, string) {}
func (stubAccounts) Run(context.Context)                                   {}
func (stubAccounts) Close() error                                          { return nil }
func (stubAccounts) FindLogin(http.ResponseWriter, *http.Request, string) (string, string, bool) {
	return "", "", false
}

// newTestServer is a server with stubAccounts, and what it logs.
func newTestServer(t *testing.T) (*Server, *logBuffer) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), store.FileName), nil)
	if err != nil {
		t.Fatal(err)
	}
	logs := &logBuffer{}
	s, err := New(Options{Store: db, Accounts: stubAccounts{}, TTL: 10 * time.Minute, Logf: logs.logf})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, logs
}

// A device reaches the server directly at an address in its certificate.
func TestVia(t *testing.T) {
	s := &Server{localHosts: []string{"192.168.1.10", "tower.local", "::1", "localhost", "127.0.0.1"}}
	for host, want := range map[string]string{
		"192.168.1.10":      "local",
		"tower.local:8443":  "local",
		"[::1]:8443":        "local",
		"127.0.0.1:8443":    "local",
		"192.168.1.11:8443": "web",
		"clips.example.com": "web",
		"":                  "",
	} {
		if got := s.via(host); got != want {
			t.Errorf("via(%q) = %q, want %q", host, got, want)
		}
	}
}
