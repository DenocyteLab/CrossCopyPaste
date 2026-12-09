package owner_test

import (
	"net/http"
	"testing"
)

// When the database can't say whether a token is good (an I/O error, a full
// or locked disk), the answer is "try again", not "revoked": apps forget their
// setup on a 401.
func TestDatabaseTroubleIsNotRevoked(t *testing.T) {
	e := newEnv(t, 1<<20, nil)
	e.setUp()
	_, token := e.AddDevice("Pixel")
	e.DB.Close()
	resp, body := e.Device(token, "GET", "/clip", nil)
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	resp, body = e.Web("GET", "/api/devices", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("the browser: %d %s", resp.StatusCode, body)
	}
	e.HasProblem("problem server-error")
}
