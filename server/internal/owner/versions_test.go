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

// The status says the newest version of each app for its update notice: a
// server of your own, its own version (as its tag, v0.6.1, says it); a test or
// source build, nothing.
func TestNewestApps(t *testing.T) {
	type status struct {
		Apps map[string]string `json:"apps"`
	}
	e := newEnv(t, 1024, nil)
	resp, body := e.Request(e.Plain, "GET", "/api/status", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if st := relaytest.Decode[status](t, body); st.Apps != nil {
		t.Fatalf("a build with no release version: %s", body)
	}
	// A release image's version is its tag.
	e = newEnv(t, 1024, nil, func(_ *owner.Options, r *relay.Options) { r.Version = "v0.6.1" })
	resp, body = e.Request(e.Plain, "GET", "/api/status", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	st := relaytest.Decode[status](t, body)
	want := map[string]string{"android": "0.6.1", "macos": "0.6.1", "windows": "0.6.1", "cli": "0.6.1"}
	if len(st.Apps) != len(want) {
		t.Fatalf("%s", body)
	}
	for kind, v := range want {
		if st.Apps[kind] != v {
			t.Fatalf("%s: %s", kind, body)
		}
	}
}
