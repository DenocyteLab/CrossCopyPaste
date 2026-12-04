package relay

import (
	"net/http"
	"strings"
	"testing"
)

func TestCloudReports(t *testing.T) {
	e := newCloudEnv(t)
	p := e.signUp("ana@example.com")
	acct, _ := e.db.AccountByEmail("ana@example.com")
	resp, body := e.deviceSignIn(p, "Phone")
	expect(t, resp, body, http.StatusCreated)
	phone := decode[map[string]string](t, body)

	// On by default, and the apps hear so.
	resp, body = e.device(phone["token"], "GET", "/device", nil)
	if decode[map[string]any](t, body)["reports"] != true {
		t.Fatalf("device: %s", body)
	}
	resp, body = e.device(phone["token"], "POST", "/device/report", map[string]any{"kind": "decrypt-failed", "os": "Android 15", "count": 2},
		"X-Ccopy-App", "android/0.3.1")
	expect(t, resp, body, http.StatusNoContent)
	e.hasProblem(`problem app-report kind=decrypt-failed account=` + acct.ID + ` device=` + phone["id"] + ` app=android/0.3.1 os="Android 15" count=2`)

	// The web app's: the browser stands in for the system.
	resp, body = e.web("POST", "/api/report", map[string]any{"kind": "clipboard-failed", "os": "ignored"}, "User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0 Safari/537.36")
	expect(t, resp, body, http.StatusNoContent)
	e.hasProblem(`problem app-report kind=clipboard-failed account=` + acct.ID + ` device=web app=web os="Chrome on Windows" count=1`)

	// Only known kinds, and nothing odd for the system.
	resp, body = e.device(phone["token"], "POST", "/device/report", map[string]any{"kind": "my clip was: hello"})
	expect(t, resp, body, http.StatusBadRequest)
	resp, body = e.device(phone["token"], "POST", "/device/report", map[string]any{"kind": "offline", "os": "Android\n15"})
	expect(t, resp, body, http.StatusNoContent)
	e.hasProblem(`problem app-report kind=offline account=` + acct.ID + ` device=` + phone["id"] + ` app="" os="" count=1`)

	// Turned off for the account: the apps hear so, and any that still come aren't kept.
	resp, body = e.web("PUT", "/api/account/reports", map[string]bool{"on": false})
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.web("GET", "/api/status", nil)
	if decode[map[string]any](t, body)["reports"] != false {
		t.Fatalf("status: %s", body)
	}
	resp, body = e.device(phone["token"], "GET", "/device", nil)
	if decode[map[string]any](t, body)["reports"] != false {
		t.Fatalf("device: %s", body)
	}
	before := len(e.problems())
	resp, body = e.device(phone["token"], "POST", "/device/report", map[string]any{"kind": "decrypt-failed"})
	expect(t, resp, body, http.StatusNoContent)
	if len(e.problems()) != before {
		t.Fatalf("logged anyway: %s", e.problems()[len(e.problems())-1])
	}
	resp, body = e.web("PUT", "/api/account/reports", map[string]bool{"on": true})
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.web("PUT", "/api/account/reports", map[string]any{})
	expect(t, resp, body, http.StatusBadRequest)

	// A few an hour, per device.
	n := 0
	for i := 0; i < 20; i++ {
		resp, _ = e.device(phone["token"], "POST", "/device/report", map[string]any{"kind": "offline"})
		if resp.StatusCode == http.StatusTooManyRequests {
			break
		}
		n++
	}
	if n >= 20 || n > reportsPerHour {
		t.Fatalf("%d reports went through", n)
	}
	// Never an address.
	for _, l := range e.problems() {
		if strings.Contains(l, "@") {
			t.Errorf("an address in: %s", l)
		}
	}
}
