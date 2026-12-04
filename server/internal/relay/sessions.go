package relay

// Browser sessions: a random cookie that stands for a signed-in account,
// kept in the database (only its hash), so restarts and updates don't sign
// anyone out. Another random cookie says which browser it is, for as long as
// it's signed in: so it's one line in the list of browsers, and a browser that
// was signed out there can't sign itself in again.
//
//	GET    /api/browsers       {"browsers": [{"id", "browser", "signedIn", "lastSeen", "current"}], "now"}
//	DELETE /api/browsers/{id}  signs one out
//	DELETE /api/browsers       signs out all but this one
//	POST   /api/browsers/keep  this one stays signed in (it has the sign-in key)

import (
	"net/http"
	"time"

	"crosscopypaste/server/internal/db"
	"crosscopypaste/server/internal/passkey"
)

const (
	sessionCookie = "ccopy_session"
	browserCookie = "ccopy_browser"
	// How long the browser's cookie lasts, unless it signs out: a little
	// longer than a browser may stay signed in unused.
	browserCookieAge = db.SessionKept + 24*time.Hour
)

func setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

// startSession signs the browser in to an account and sets its cookies.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, accountID string) error {
	which := cookieValue(r, browserCookie)
	if len(which) != len(db.RandomToken()) {
		which = db.RandomToken()
	}
	token, err := s.db.CreateSession(accountID, s.browser(r, accountID, which))
	if err != nil {
		return err
	}
	s.setSession(w, token, which)
	return nil
}

// continueSession signs a browser in again that stayed signed in;
// db.ErrNotFound if it was signed out meanwhile.
func (s *Server) continueSession(w http.ResponseWriter, r *http.Request, accountID string) error {
	which := cookieValue(r, browserCookie)
	if which == "" {
		return db.ErrNotFound
	}
	token, err := s.db.ContinueSession(accountID, s.browser(r, accountID, which))
	if err != nil {
		return err
	}
	s.setSession(w, token, which)
	return nil
}

func (s *Server) setSession(w http.ResponseWriter, token, which string) {
	setCookie(w, sessionCookie, token, 0)
	setCookie(w, browserCookie, which, int(browserCookieAge/time.Second))
}

func (s *Server) browser(r *http.Request, accountID, which string) db.Browser {
	return db.Browser{Which: s.hmac("browser", accountID, which), Name: passkey.Browser(r.UserAgent()), Host: cleanHost(r.Host)}
}

// session returns the account the request's session is signed in to, and
// keeps the session alive.
func (s *Server) session(r *http.Request) (string, bool) {
	return s.db.Session(sessionToken(r))
}

// endSession signs the request's session out and clears its cookies.
func (s *Server) endSession(w http.ResponseWriter, r *http.Request) {
	if token := sessionToken(r); token != "" {
		if err := s.db.EndSession(token); err != nil {
			s.logf("error: %v", err)
		}
	}
	setCookie(w, sessionCookie, "", -1)
	setCookie(w, browserCookie, "", -1)
}

func sessionToken(r *http.Request) string { return cookieValue(r, sessionCookie) }

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

type browserJSON struct {
	ID       string    `json:"id"`
	Browser  string    `json:"browser"`
	SignedIn time.Time `json:"signedIn"`
	LastSeen time.Time `json:"lastSeen"`
	Current  bool      `json:"current"`
	// On your own server: the address it signed in at. On the Cloud it's always the same.
	Host string `json:"host,omitempty"`
}

func (s *Server) apiBrowsers(w http.ResponseWriter, r *http.Request, acct string) {
	list, err := s.db.Sessions(acct, sessionToken(r))
	if err != nil {
		s.internalError(w, err)
		return
	}
	out := []browserJSON{}
	for _, b := range list {
		j := browserJSON{ID: b.ID, Browser: b.Browser, SignedIn: b.SignedIn, LastSeen: b.LastSeen, Current: b.Current}
		if !s.cloud {
			j.Host = b.Host
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, map[string]any{"browsers": out, "now": s.auth.now().UTC()})
}

func (s *Server) apiEndBrowser(w http.ResponseWriter, r *http.Request, acct string) {
	if err := s.db.EndBrowser(acct, r.PathValue("id")); err != nil {
		s.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) apiEndBrowsers(w http.ResponseWriter, r *http.Request, acct string) {
	if err := s.db.EndOtherSessions(acct, sessionToken(r)); err != nil {
		s.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) apiKeepBrowser(w http.ResponseWriter, r *http.Request, _ string) {
	if err := s.db.KeepSession(sessionToken(r)); err != nil {
		s.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
