package owner_test

import (
	"net/http"
	"testing"

	"crosscopypaste/server/internal/auth"
	"crosscopypaste/server/internal/relay"
	"crosscopypaste/server/internal/relaytest"
)

// On your own server, each browser says the address it signed in at: at home,
// or through a public one.
func TestBrowserHost(t *testing.T) {
	e := newEnv(t, 1<<20, nil)
	e.setUp()
	for _, host := range []string{"192.168.1.10:8443", "clips.example.com"} {
		resp, body := e.Web("POST", "/api/login", e.signedChallengeFor(auth.ProofLogin, e.key), "Host", host)
		relaytest.Expect(t, resp, body, http.StatusOK)
		resp, body = e.Web("GET", "/api/browsers", nil, "Host", host) // its cookies are that address's
		relaytest.Expect(t, resp, body, http.StatusOK)
		if got := relaytest.Decode[browserList](t, body).Browsers; len(got) == 0 || !got[0].Current || got[0].Host != host {
			t.Fatalf("signed in at %s: %+v", host, got)
		}
	}
}

type browserList struct {
	Browsers []relay.BrowserJSON `json:"browsers"`
}
