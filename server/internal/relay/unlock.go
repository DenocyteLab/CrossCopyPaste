package relay

// Unlocking a browser with a phone (docs/protocol.md, Unlocking a browser
// with a phone). A browser that signed in with a passkey that can't unlock
// shows a QR code; a phone on the same account scans it and hands over the
// content key, locked with a key only that browser can make. The browser's
// public key is in the QR code and never comes here, so the server can't open
// what it passes on. A number made from that key, which the person compares on
// both screens, gives away a key put in its place.
//
//	POST   /api/unlock              -> 201 {"id", "expiresIn"} (signed in)
//	GET    /api/unlock/{id}         -> 204 not yet; 200 {"publicKey", "wrappedKey"}, once; 410 refused; 404 expired
//	DELETE /api/unlock/{id}         -> 204: no longer wanted
//	GET    /device/unlock/{id}      -> 200 {"browser", "age"}: what's asking, and since how many seconds; 404 not this account's, or expired
//	POST   /device/unlock/{id}      {"publicKey", "wrappedKey"} -> 204
//	DELETE /device/unlock/{id}      -> 204: refused
//
// Requests are only in memory, and last five minutes.

import (
	"net/http"
	"sync"
	"time"

	"crosscopypaste/server/internal/db"
	"crosscopypaste/server/internal/passkey"
)

const (
	unlockTTL = 5 * time.Minute
	// maxUnlocks is how many requests an account may have at once: a new one
	// beyond it drops the oldest.
	maxUnlocks = 5
	// unlockKeySize is an uncompressed P-256 public key's.
	unlockKeySize = 65
)

type unlockRequest struct {
	account string
	browser string // "Chrome on Windows"
	expires time.Time
	asked   time.Time
	refused bool
	// The phone's answer: its public key, and the content key wrapped.
	publicKey, wrappedKey []byte
}

type unlocks struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]*unlockRequest
}

func newUnlocks(now func() time.Time) *unlocks {
	return &unlocks{now: now, m: map[string]*unlockRequest{}}
}

func (u *unlocks) add(account, browser string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	now, n, oldest := u.now(), 0, ""
	for id, r := range u.m {
		switch {
		case !now.Before(r.expires):
			delete(u.m, id)
		case r.account == account:
			n++
			if oldest == "" || r.expires.Before(u.m[oldest].expires) {
				oldest = id
			}
		}
	}
	if n >= maxUnlocks {
		delete(u.m, oldest)
	}
	id := randomBase64URL(16)
	u.m[id] = &unlockRequest{account: account, browser: browser, expires: now.Add(unlockTTL), asked: now}
	return id
}

// with runs f on the account's request; false if it has none by that id.
func (u *unlocks) with(id, account string, f func(*unlockRequest)) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	r := u.m[id]
	if r == nil || r.account != account || !u.now().Before(r.expires) {
		return false
	}
	f(r)
	return true
}

func (u *unlocks) remove(id, account string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if r := u.m[id]; r != nil && r.account == account {
		delete(u.m, id)
	}
}

const unlockGone = "that code expired, or was for another account. Show a new one in the browser"

func (s *Server) apiUnlockStart(w http.ResponseWriter, r *http.Request, acct string) {
	if !s.limits.allow("unlock:"+acct, 20, 10*time.Minute) {
		tooManyRequests(w, 10*time.Minute)
		return
	}
	id := s.unlocks.add(acct, passkey.Browser(r.UserAgent()))
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "expiresIn": int(unlockTTL / time.Second)})
}

func (s *Server) apiUnlockPoll(w http.ResponseWriter, r *http.Request, acct string) {
	id := r.PathValue("id")
	var got unlockRequest
	if !s.unlocks.with(id, acct, func(u *unlockRequest) { got = *u }) {
		apiError(w, http.StatusNotFound, unlockGone)
		return
	}
	switch {
	case got.refused:
		s.unlocks.remove(id, acct)
		apiError(w, http.StatusGone, "your phone said no")
	case got.wrappedKey == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		s.unlocks.remove(id, acct)
		writeJSON(w, http.StatusOK, map[string]any{"publicKey": b64(got.publicKey), "wrappedKey": b64(got.wrappedKey)})
	}
}

func (s *Server) apiUnlockCancel(w http.ResponseWriter, r *http.Request, acct string) {
	s.unlocks.remove(r.PathValue("id"), acct)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deviceUnlock(w http.ResponseWriter, r *http.Request, d db.Device) {
	var browser string
	var asked time.Time
	ok := s.unlocks.with(r.PathValue("id"), d.AccountID, func(u *unlockRequest) { browser, asked = u.browser, u.asked })
	if !ok {
		apiError(w, http.StatusNotFound, unlockGone)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"browser": browser, "age": int(s.unlocks.now().Sub(asked) / time.Second)})
}

func (s *Server) deviceUnlockAnswer(w http.ResponseWriter, r *http.Request, d db.Device) {
	var req struct {
		PublicKey  b64 `json:"publicKey"`
		WrappedKey b64 `json:"wrappedKey"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.PublicKey) != unlockKeySize || req.PublicKey[0] != 4 || len(req.WrappedKey) != wrappedKeySize {
		apiError(w, http.StatusBadRequest, "that isn't a key for a browser")
		return
	}
	answered := false
	ok := s.unlocks.with(r.PathValue("id"), d.AccountID, func(u *unlockRequest) {
		if u.refused || u.wrappedKey != nil {
			return
		}
		u.publicKey, u.wrappedKey, answered = req.PublicKey, req.WrappedKey, true
	})
	if !ok || !answered {
		apiError(w, http.StatusNotFound, unlockGone)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deviceUnlockRefuse(w http.ResponseWriter, r *http.Request, d db.Device) {
	s.unlocks.with(r.PathValue("id"), d.AccountID, func(u *unlockRequest) {
		u.refused, u.publicKey, u.wrappedKey = true, nil, nil
	})
	w.WriteHeader(http.StatusNoContent)
}
