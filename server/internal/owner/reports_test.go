package owner_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/relay"
	"crosscopypaste/server/internal/relaytest"
)

// An app's problem reports: only known kinds, a problem line only while the
// owner has them on, and at most ReportsPerHour an hour for each device.
func TestDeviceReports(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	_, token := e.AddDevice("Phone")
	report := func(kind string) (*http.Response, string) {
		return e.Device(token, "POST", "/device/report", map[string]any{"kind": kind, "os": "Android 17", "count": 3}, "X-Ccopy-App", "android/0.5.1")
	}
	resp, body := report("made-up")
	relaytest.Expect(t, resp, body, http.StatusBadRequest)

	signIn := func() {
		resp, body := e.signIn(e.key)
		relaytest.Expect(t, resp, body, http.StatusOK)
	}
	signIn()
	resp, body = e.Web("PUT", "/api/account/reports", map[string]bool{"on": false})
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	before := len(e.Problems())
	resp, body = report("decrypt-failed")
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	if len(e.Problems()) != before {
		t.Fatalf("reports are off, but: %v", e.Problems()[before:])
	}
	resp, body = e.Web("PUT", "/api/account/reports", map[string]bool{"on": true})
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	resp, body = report("offline")
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	if p := e.Problems(); len(p) == before || !strings.Contains(p[len(p)-1], "app-report kind=offline") || !strings.Contains(p[len(p)-1], "count=3") {
		t.Fatalf("no app-report line: %v", p[before:])
	}

	for range relay.ReportsPerHour - 2 {
		resp, body = report("clipboard-failed")
		relaytest.Expect(t, resp, body, http.StatusNoContent)
	}
	resp, body = report("clipboard-failed")
	relaytest.Expect(t, resp, body, http.StatusTooManyRequests)
	e.Clock.Advance(time.Hour)
	resp, body = report("clipboard-failed")
	relaytest.Expect(t, resp, body, http.StatusNoContent)
}
