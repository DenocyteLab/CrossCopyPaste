package relay

// Premium with a promo code (Cross Copy Paste Cloud). A code for the whole
// price gives Premium at once; one for less needs the rest paid, which comes
// with the payment provider.

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"crosscopypaste/server/internal/db"
)

// apiPromo checks a code without using it: {code} answers {code, percent,
// price}, the price with the code.
func (s *Server) apiPromo(w http.ResponseWriter, r *http.Request, acctID string) {
	code, ok := s.promoCode(w, r, acctID)
	if !ok {
		return
	}
	p, err := s.db.Promo(code)
	if err != nil {
		s.promoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": p.Code, "percent": p.Percent, "price": priceWith(s.cur().Price, p.Percent)})
}

// apiPremium gets Premium with a code for the whole price: {code} answers
// {plan, limits}.
func (s *Server) apiPremium(w http.ResponseWriter, r *http.Request, acctID string) {
	code, ok := s.promoCode(w, r, acctID)
	if !ok {
		return
	}
	if err := s.db.UsePromo(code, acctID); err != nil {
		s.promoError(w, err)
		return
	}
	s.logf("an account got Premium with a promo code")
	plan, l := s.plan(acctID)
	writeJSON(w, http.StatusOK, map[string]any{"plan": plan, "limits": l})
}

func (s *Server) promoCode(w http.ResponseWriter, r *http.Request, acctID string) (string, bool) {
	var req struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return "", false
	}
	if !s.limits.allow("promo:"+acctID, 30, time.Hour) || !s.limits.allow("promo-ip:"+clientIP(r), 60, time.Hour) {
		tooManyRequests(w, time.Hour)
		return "", false
	}
	code := db.CleanPromo(req.Code)
	if code == "" {
		s.promoError(w, db.ErrBadPromo)
		return "", false
	}
	return code, true
}

func (s *Server) promoError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrBadPromo):
		apiError(w, http.StatusNotFound, "that code isn't right, or it was used or has expired")
	case errors.Is(err, db.ErrAlreadyPremium):
		apiError(w, http.StatusConflict, "you already have Premium")
	case errors.Is(err, db.ErrPromoNotFree):
		apiError(w, http.StatusPaymentRequired, "that code doesn't cover the whole price, and paying isn't open yet")
	default:
		s.internalError(w, err)
	}
}

var dollars = regexp.MustCompile(`^\$(\d{1,6})\.(\d\d)$`)

// priceWith is a price like "$4.99" with a percentage off, rounded to the
// cent. A price written some other way only becomes "$0" at 100%.
func priceWith(price string, percent int) string {
	if percent >= 100 {
		return "$0"
	}
	m := dollars.FindStringSubmatch(price)
	if m == nil {
		return ""
	}
	whole, _ := strconv.Atoi(m[1])
	part, _ := strconv.Atoi(m[2])
	cents := ((whole*100+part)*(100-percent) + 50) / 100
	return fmt.Sprintf("$%d.%02d", cents/100, cents%100)
}
