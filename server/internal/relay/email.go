package relay

// Changing an account's email address (Cloud). The owner asks, with a fresh
// proof of the password (or a passkey); a link goes to the new address;
// opening it makes the change, and the old address is told. Whether the new
// address already has an account, or is barred, only shows on the link's
// page: so only whoever reads that address learns it.

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"crosscopypaste/server/internal/db"
	mailer "crosscopypaste/server/internal/mail"
)

// emailChangeJSON is a change waiting for its link to be opened.
type emailChangeJSON struct {
	Email   string    `json:"email"`
	Expires time.Time `json:"expires"`
}

// emailChangeAfter is when an account's owner may change its address again,
// or zero if they may now.
func (s *Server) emailChangeAfter(acct db.Account) time.Time {
	if acct.EmailChanged.IsZero() {
		return time.Time{}
	}
	if after := acct.EmailChanged.Add(db.EmailChangeEvery); s.auth.now().Before(after) {
		return after
	}
	return time.Time{}
}

// apiChangeEmail starts changing the account's address: {"email"} and a
// fresh proof → 202 {"emailChange"}. Within a month of the last change, 409
// {"error", "after"}.
func (s *Server) apiChangeEmail(w http.ResponseWriter, r *http.Request, acctID string) {
	var req struct {
		proof
		Email string `json:"email"`
	}
	if !readPasskeyJSON(w, r, &req) {
		return
	}
	email, err := cleanEmail(req.Email)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, err := s.db.Account(acctID)
	if err != nil {
		s.internalError(w, err)
		return
	}
	if email == acct.Email {
		apiError(w, http.StatusBadRequest, "that's the address your account already uses")
		return
	}
	if after := s.emailChangeAfter(acct); !after.IsZero() {
		w.Header().Set("Retry-After", strconv.Itoa(int(after.Sub(s.auth.now())/time.Second)+1))
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "you can change your email once a month: next on " + after.UTC().Format("2 January 2006"),
			"after": after,
		})
		return
	}
	if _, ok := s.recheck(w, r, acct.ID, proofEmail, req.proof); !ok {
		return
	}
	if !s.emailLimit(w, r, db.CodeEmail, email) {
		return
	}
	s.sendEmailLink(w, acct, email)
}

// apiResendEmailChange sends the waiting change's link again (a new one:
// the old one stops working) → 202 {"emailChange"}.
func (s *Server) apiResendEmailChange(w http.ResponseWriter, r *http.Request, acctID string) {
	acct, err := s.db.Account(acctID)
	if err != nil {
		s.internalError(w, err)
		return
	}
	c, err := s.db.PendingEmailChange(acctID)
	switch {
	case errors.Is(err, db.ErrNotFound):
		apiError(w, http.StatusNotFound, "no change of address is waiting: start again")
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	if !s.emailLimit(w, r, db.CodeEmail, c.NewEmail) {
		return
	}
	s.sendEmailLink(w, acct, c.NewEmail)
}

// sendEmailLink makes a link for a change of address, emails it to the new
// address, and answers 202 {"emailChange"}.
func (s *Server) sendEmailLink(w http.ResponseWriter, acct db.Account, email string) {
	token, c, err := s.db.StartEmailChange(acct.ID, email)
	if err != nil {
		s.internalError(w, err)
		return
	}
	s.sendMail(mailer.Message{To: email, Kind: mailer.ConfirmEmail, Address: acct.Email, Token: token})
	writeJSON(w, http.StatusAccepted, map[string]any{"emailChange": emailChangeJSON{c.NewEmail, c.Expires}})
}

// apiCancelEmailChange drops the waiting change: its link stops working.
func (s *Server) apiCancelEmailChange(w http.ResponseWriter, r *http.Request, acctID string) {
	if err := s.db.CancelEmailChange(acctID); err != nil {
		s.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiConfirmEmail is the link being opened: {"token"} → {"email"}. It needs
// no session: the link can be opened anywhere. 404: the link ran out, was
// used, or was replaced; 409: the address has an account, or is barred.
func (s *Server) apiConfirmEmail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !s.limits.allow("confirm-email-ip:"+clientIP(r), 30, time.Hour) {
		tooManyRequests(w, time.Hour)
		return
	}
	was, email, err := s.db.FinishEmailChange(req.Token)
	switch {
	case errors.Is(err, db.ErrUnknownLink):
		apiError(w, http.StatusNotFound, "this link has run out: links work once, for 24 hours")
		return
	case errors.Is(err, db.ErrExists):
		apiError(w, http.StatusConflict, "this address can't be used: it has an account already, or it can't have one")
		return
	case errors.Is(err, db.ErrSuspended):
		s.suspendedError(w)
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	s.logf("account email changed")
	s.sendMail(mailer.Message{To: was.Email, Kind: mailer.EmailChanged, Address: email, When: s.auth.now(), Contact: s.cur().Contact})
	writeJSON(w, http.StatusOK, map[string]string{"email": email})
}
