package relay

// What a kind of account (Accounts) uses from the server it plugs into:
// the database, sign-in, sessions and how to answer, the same way the
// server's own handlers do.

import (
	"errors"
	"net/http"
	"time"

	"crosscopypaste/server/internal/auth"
	"crosscopypaste/server/internal/clips"
	"crosscopypaste/server/internal/httpapi"
	"crosscopypaste/server/internal/store"
)

// SuspendedError is an account that's suspended (Accounts.Allowed): apps and
// the web app get 403 with "suspended": true. Contact is where to write
// about it, if anywhere.
type SuspendedError struct{ Contact string }

func (e SuspendedError) Error() string {
	if e.Contact != "" {
		return "this account is suspended: write to " + e.Contact
	}
	return "this account is suspended"
}

// isRefusal reports whether err is a reason an account may not do
// something (from Accounts.Allowed), rather than something going wrong.
func isRefusal(err error) bool {
	_, ok := errors.AsType[SuspendedError](err)
	return ok
}

// Refuse answers for an account that isn't allowed (Accounts.Allowed): 403
// for a SuspendedError, 500 for anything else.
func (s *Server) Refuse(w http.ResponseWriter, err error) {
	if e, ok := errors.AsType[SuspendedError](err); ok {
		httpapi.WriteJSON(w, http.StatusForbidden, map[string]any{"error": e.Error(), "suspended": true})
		return
	}
	s.InternalError(w, err)
}

// Store is the server's database.
func (s *Server) Store() *store.DB { return s.db }

// Auth hands out and checks sign-in challenges.
func (s *Server) Auth() *auth.Auth { return s.auth }

// Clips are the clips waiting.
func (s *Server) Clips() *clips.Store { return s.clips }

// Limiter counts requests, for rate limits.
func (s *Server) Limiter() *httpapi.Limiter { return s.limits }

// Now is the server's clock.
func (s *Server) Now() time.Time { return s.now() }

// Logf writes to the server's log.
func (s *Server) Logf(format string, args ...any) { s.logf(format, args...) }

// Problem logs a problem line (problems.go).
func (s *Server) Problem(kind string, kv ...any) { s.problem(kind, kv...) }

// HMAC signs values with the server's key: for what's kept or handed out
// that only the server can make.
func (s *Server) HMAC(parts ...string) []byte { return s.hmac(parts...) }

// SignedIn passes the account the browser is signed in to, or answers 401;
// an account that isn't allowed (Accounts.Allowed) gets 403.
func (s *Server) SignedIn(next func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return s.signedIn(next)
}

// SignedInEvenSuspended is SignedIn that lets an account that isn't allowed
// through: for deleting it, say.
func (s *Server) SignedInEvenSuspended(next func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return s.signedInEvenSuspended(next)
}

// DeviceAuth passes the device a request's token belongs to (see handler.go).
func (s *Server) DeviceAuth(next func(http.ResponseWriter, *http.Request, store.Device)) http.Handler {
	return s.deviceAuth(next)
}

// DeviceAuthEvenSuspended is DeviceAuth that lets an account that isn't
// allowed through.
func (s *Server) DeviceAuthEvenSuspended(next func(http.ResponseWriter, *http.Request, store.Device)) http.Handler {
	return s.deviceAuthEvenSuspended(next)
}

// SignedInAs finishes signing in once the password was proved: a browser gets
// a session, an app (device) its own device and token, and both the content
// key wrapped by the password (see api.go).
func (s *Server) SignedInAs(w http.ResponseWriter, r *http.Request, acct store.Account, device *DeviceRequest, how string, extra map[string]any) {
	s.signedInAs(w, r, acct, device, how, extra, true)
}

// SignedInWithoutKey finishes a sign-in that didn't prove the password (a
// passkey's): no content key wrapped by the password, which would let someone
// guess the password offline. The client gets it, if it needs it, by proving
// the password (POST /api/key, /device/key).
func (s *Server) SignedInWithoutKey(w http.ResponseWriter, r *http.Request, acct store.Account, device *DeviceRequest, how string, extra map[string]any) {
	s.signedInAs(w, r, acct, device, how, extra, false)
}

// StartSession signs the browser in to an account.
func (s *Server) StartSession(w http.ResponseWriter, r *http.Request, account string) error {
	return s.startSession(w, r, account)
}

// EndSession signs the request's browser out.
func (s *Server) EndSession(w http.ResponseWriter, r *http.Request) { s.endSession(w, r) }

// SessionToken is the request's session cookie, or "".
func SessionToken(r *http.Request) string { return sessionToken(r) }
