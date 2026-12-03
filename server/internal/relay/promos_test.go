package relay

import (
	"net/http"
	"testing"
	"time"

	"crosscopypaste/server/internal/db"
)

func TestPromoCodes(t *testing.T) {
	e := newCloudEnv(t)
	resp, body := e.web("POST", "/api/promo", map[string]string{"code": "CCOPY-2222-2222-2222"})
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.web("POST", "/api/premium", map[string]string{"code": "CCOPY-2222-2222-2222"})
	expect(t, resp, body, http.StatusUnauthorized)

	e.signUp("ann@example.com")
	free, err := e.db.AddPromo(100, time.Time{}, "")
	if err != nil {
		t.Fatal(err)
	}
	part, _ := e.db.AddPromo(30, time.Time{}, "")

	for _, bad := range []string{"", "hello", "CCOPY-2222-2222-2222"} {
		resp, body = e.web("POST", "/api/promo", map[string]string{"code": bad})
		expect(t, resp, body, http.StatusNotFound)
		resp, body = e.web("POST", "/api/premium", map[string]string{"code": bad})
		expect(t, resp, body, http.StatusNotFound)
	}

	type check struct {
		Code    string `json:"code"`
		Percent int    `json:"percent"`
		Price   string `json:"price"`
	}
	resp, body = e.web("POST", "/api/promo", map[string]string{"code": part.Code})
	expect(t, resp, body, http.StatusOK)
	if got := decode[check](t, body); got != (check{part.Code, 30, "$3.49"}) {
		t.Fatalf("30%%: %+v", got)
	}
	resp, body = e.web("POST", "/api/premium", map[string]string{"code": part.Code})
	expect(t, resp, body, http.StatusPaymentRequired)

	// Checking a code doesn't use it; typed any way, it's the same code.
	for range 2 {
		resp, body = e.web("POST", "/api/promo", map[string]string{"code": " " + free.Code[6:] + " "})
		expect(t, resp, body, http.StatusOK)
		if got := decode[check](t, body); got != (check{free.Code, 100, "$0"}) {
			t.Fatalf("100%%: %+v", got)
		}
	}
	resp, body = e.web("POST", "/api/premium", map[string]string{"code": free.Code})
	expect(t, resp, body, http.StatusOK)
	type status struct {
		Plan   string `json:"plan"`
		Limits limits `json:"limits"`
	}
	plan, _ := e.db.Plan(db.PlanPremium)
	premium := limits{ClipBytes: plan.ClipBytes, Devices: plan.Devices}
	if got := decode[status](t, body); got.Plan != "premium" || got.Limits != premium {
		t.Fatalf("after: %+v", got)
	}
	resp, body = e.web("GET", "/api/status", nil)
	if got := decode[status](t, body); got.Plan != "premium" || got.Limits != premium {
		t.Fatalf("status: %+v", got)
	}
	resp, body = e.web("POST", "/api/premium", map[string]string{"code": free.Code})
	expect(t, resp, body, http.StatusConflict)

	// Guessing is slowed down.
	for range 40 {
		resp, body = e.web("POST", "/api/promo", map[string]string{"code": "CCOPY-2222-2222-2222"})
	}
	expect(t, resp, body, http.StatusTooManyRequests)
}

func TestPriceWith(t *testing.T) {
	for _, c := range []struct {
		price   string
		percent int
		want    string
	}{
		{"$4.99", 100, "$0"}, {"$4.99", 30, "$3.49"}, {"$4.99", 50, "$2.50"}, {"$4.99", 1, "$4.94"}, {"$4.99", 99, "$0.05"},
		{"€4,99", 30, ""}, {"€4,99", 100, "$0"}, {"", 30, ""},
	} {
		if got := priceWith(c.price, c.percent); got != c.want {
			t.Errorf("%s, %d%% off: %q, want %q", c.price, c.percent, got, c.want)
		}
	}
}

func TestNoPromoCodesWhenSelfHosted(t *testing.T) {
	e := newTestEnv(t, 1024, nil)
	resp, body := e.web("POST", "/api/promo", map[string]string{"code": "CCOPY-2222-2222-2222"})
	expect(t, resp, body, http.StatusNotFound)
}
