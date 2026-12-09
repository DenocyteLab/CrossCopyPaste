package owner_test

import (
	"net/http"
	"testing"

	"crosscopypaste/server/internal/owner"
	"crosscopypaste/server/internal/relay"
	"crosscopypaste/server/internal/relaytest"
)

// An app older than its kind's minimum, or of that kind with no version, is
// told to update, everywhere but the status; newer apps, other kinds and
// browsers carry on.
func TestTooOldApps(t *testing.T) {
	e := newEnv(t, 1024, nil, func(_ *owner.Options, r *relay.Options) {
		r.MinApps = map[string]string{"android": "0.4.0"}
	})
	e.setUp()
	_, token := e.AddDevice("Phone")
	resp, body := e.Device(token, "GET", "/clip", nil, "X-Ccopy-App", "android/0.3.9")
	relaytest.Expect(t, resp, body, http.StatusUpgradeRequired)
	got := relaytest.Decode[struct {
		Update bool   `json:"update"`
		Min    string `json:"min"`
	}](t, body)
	if !got.Update || got.Min != "0.4.0" {
		t.Fatalf("%s", body)
	}
	for _, app := range []string{"android/0.4.0", "android/0.10.1", "windows/0.1.0", "windows", ""} {
		resp, body = e.Device(token, "GET", "/clip", nil, "X-Ccopy-App", app)
		relaytest.Expect(t, resp, body, http.StatusNoContent)
	}
	// An app of a kind with a minimum that doesn't say its version is too
	// old as well: on a device's calls, and on signing in.
	for _, app := range []string{"android", "android/"} {
		resp, body = e.Device(token, "GET", "/clip", nil, "X-Ccopy-App", app)
		relaytest.Expect(t, resp, body, http.StatusUpgradeRequired)
		resp, body = e.Request(e.Plain, "POST", "/api/login/start", map[string]string{}, "X-Ccopy-App", app)
		relaytest.Expect(t, resp, body, http.StatusUpgradeRequired)
	}
	resp, body = e.Request(e.Plain, "GET", "/api/status", nil, "X-Ccopy-App", "android/0.3.9")
	relaytest.Expect(t, resp, body, http.StatusOK)
	st := relaytest.Decode[struct {
		Protocol int               `json:"protocol"`
		MinApps  map[string]string `json:"minApps"`
	}](t, body)
	if st.Protocol != relay.Protocol || st.MinApps["android"] != "0.4.0" {
		t.Fatalf("status: %s", body)
	}
	// It can change while the server runs.
	e.Server.SetLive(relay.Live{TTL: 10 * 60e9})
	resp, body = e.Device(token, "GET", "/clip", nil, "X-Ccopy-App", "android/0.3.9")
	relaytest.Expect(t, resp, body, http.StatusNoContent)
}
