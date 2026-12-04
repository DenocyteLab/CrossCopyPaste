package relay

import (
	"net/http"
	"strings"
	"testing"
	"time"

	mailer "crosscopypaste/server/internal/mail"
)

// Settings changed while the server runs apply at once.
func TestCloudLiveSettings(t *testing.T) {
	e := newCloudEnv(t)
	e.server.SetLive(Live{Price: "$3.99", Contact: "help@example.com", TTL: 5 * time.Minute, ClipBudget: 1 << 20,
		EmailOff: map[mailer.Kind]bool{mailer.SignIn: true, mailer.Exists: true}})
	resp, body := e.web("GET", "/api/status", nil)
	expect(t, resp, body, http.StatusOK)
	if st := decode[map[string]any](t, body); st["price"] != "$3.99" || st["contact"] != "help@example.com" {
		t.Fatalf("status: %s", body)
	}

	// Codes are always sent; a turned-off email isn't.
	p := e.signUp("ana@example.com")
	resp, body = e.deviceSignIn(p, "Phone")
	expect(t, resp, body, http.StatusCreated)
	e.clk.advance(time.Minute)
	resp, body = e.web("POST", "/api/signup", map[string]string{"email": "ana@example.com"})
	expect(t, resp, body, http.StatusAccepted)
	e.mail.empty(t)

	// Back on.
	e.server.SetLive(Live{Price: "$4.99", TTL: 5 * time.Minute, ClipBudget: 1 << 20})
	resp, body = e.deviceSignIn(p, "Laptop")
	expect(t, resp, body, http.StatusCreated)
	if m := e.mail.signIn(t); m.Name != "Laptop" {
		t.Fatalf("email: %+v", m)
	}
	if st := e.status(); st.Price != "$4.99" {
		t.Fatalf("status: %+v", st)
	}
	resp, body = e.web("GET", "/api/status", nil)
	if strings.Contains(body, "contact") {
		t.Fatalf("no contact, but the status has one: %s", body)
	}
}

func TestStoreLimitsChange(t *testing.T) {
	s, clk := newTestStore(10 * time.Minute)
	if err := s.Put("a", Clip{IV: make([]byte, ivSize), Data: make([]byte, 100)}); err != nil {
		t.Fatal(err)
	}
	s.SetLimits(time.Minute, 50)
	if err := s.Put("b", Clip{IV: make([]byte, ivSize), Data: make([]byte, 100)}); err == nil {
		t.Fatal("a clip over the new budget was taken")
	}
	clk.advance(2 * time.Minute)
	if _, ok := s.Get("a"); ok {
		t.Fatal("a clip outlived the new, shorter time")
	}
}
