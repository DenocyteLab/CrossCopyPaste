package relay

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"crosscopypaste/server/internal/db"
	mailer "crosscopypaste/server/internal/mail"
	"crosscopypaste/server/internal/passkey"
)

// Server is the HTTP side. Everything about clips is end-to-end encrypted:
// the server stores and hands out ciphertext it can't read.
//
// Devices (each with its own token, "Authorization: Bearer <token>"):
//
//	POST     /device/claim  with the setup code's token instead: swap it for
//	                        the device's own, {"id", "name", "token", "wrappedKey"}
//	GET/HEAD /clip   the current clip as JSON (see clipReply), or 204 if none;
//	                 ?peek=1 doesn't count as receiving it
//	PUT/POST /clip   store a clip: {"iv": "...", "data": "...", "chars": 12}
//	DELETE   /clip   clear it
//	GET      /device this device's id, name, how it connects ("via"), plan and limits;
//	                 Cloud: its account's "email" and "deviceCount", and what "premium" gives
//	PATCH    /device rename this device: {"name": "..."} (POST works too)
//	DELETE   /device remove this device (signing out of the Cloud frees its place)
//	DELETE   /device/account  Cloud: delete the whole account, with a fresh
//	                 {"challenge", "signature"} from /api/login/start
//
// The web UI (a session cookie, see api.go) lives under /api/, and the page
// itself is served from the embedded build (webui.go). Also public:
//
//	GET /ca.crt   the local CA, for devices that talk to the server directly
//	GET /healthz
type Server struct {
	store    *Store
	db       *db.DB
	auth     *Auth
	setupMu  sync.Mutex // one first-run setup at a time
	web      http.Handler
	hasWebUI bool
	cloud    bool                 // Cross Copy Paste Cloud, not self-hosted
	live     atomic.Pointer[Live] // what can change while it runs (SetLive)
	// lastStats is the stats line last logged (by Run, every minute).
	lastStats string
	maxBytes  int64
	// maxDevices is how many devices a self-hosted server allows; 0 = no limit.
	maxDevices int
	caPEM      []byte
	caSum      string // its fingerprint, for setup codes ("" without one)

	// Cloud only.
	passkeys  *passkey.RP // nil: no passkeys
	mailer    mailer.Sender
	mailq     chan mailer.Message
	mailDone  sync.WaitGroup
	serverKey []byte
	limits    *limiter
	unlocks   *unlocks
	version   string
	logf      func(format string, args ...any)
	// The names and addresses in the server's own certificate: devices that
	// use one of them reach it directly, on the local network (or a VPN).
	localHosts []string
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /ca.crt", s.caCert)

	mux.Handle("GET /clip", s.deviceAuth(s.deviceGetClip))
	mux.Handle("PUT /clip", s.deviceAuth(s.devicePutClip))
	mux.Handle("POST /clip", s.deviceAuth(s.devicePutClip))
	mux.Handle("DELETE /clip", s.deviceAuth(s.deviceDeleteClip))
	mux.HandleFunc("POST /device/claim", s.deviceClaim)
	mux.Handle("GET /device", s.deviceAuth(s.deviceInfo))
	mux.Handle("PATCH /device", s.deviceAuth(s.deviceRename))
	mux.Handle("POST /device", s.deviceAuth(s.deviceRename)) // for HTTP clients without PATCH
	mux.Handle("DELETE /device", s.deviceAuth(s.deviceRemove))
	mux.Handle("POST /device/report", s.deviceAuth(s.deviceReport))
	if s.cloud {
		// A suspended account's owner may still delete it.
		mux.Handle("DELETE /device/account", s.deviceAuthEvenSuspended(s.deviceDeleteAccount))
		mux.Handle("POST /device/passkey", s.deviceAuth(s.devicePasskey))
		mux.Handle("GET /device/unlock/{id}", s.deviceAuth(s.deviceUnlock))
		mux.Handle("POST /device/unlock/{id}", s.deviceAuth(s.deviceUnlockAnswer))
		mux.Handle("DELETE /device/unlock/{id}", s.deviceAuth(s.deviceUnlockRefuse))
	}

	mux.Handle("/api/", browserOnly(s.apiHandler()))
	if s.web != nil {
		mux.Handle("/", s.web)
	}
	return s.logRequests(securityHeaders(mux))
}

// deviceAuth passes the device a request's token belongs to. A suspended
// account's devices get 403, not 401: a 401 tells apps the device was
// removed, and they'd forget their sign-in.
func (s *Server) deviceAuth(next func(http.ResponseWriter, *http.Request, db.Device)) http.Handler {
	return s.deviceAuthFor(next, false)
}

// deviceAuthEvenSuspended is deviceAuth that lets a suspended account through.
func (s *Server) deviceAuthEvenSuspended(next func(http.ResponseWriter, *http.Request, db.Device)) http.Handler {
	return s.deviceAuthFor(next, true)
}

func (s *Server) deviceAuthFor(next func(http.ResponseWriter, *http.Request, db.Device), evenSuspended bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var d db.Device
		tok, ok := bearerToken(r)
		if ok {
			d, ok = s.db.AuthenticateDevice(tok, cleanApp(r.Header.Get("X-Ccopy-App")), cleanHost(r.Host))
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="ccopy"`)
			apiError(w, http.StatusUnauthorized, "this device isn't set up, or was revoked: add it again in the web UI")
			return
		}
		if s.cloud && !evenSuspended && !s.notSuspended(w, d.AccountID) {
			return
		}
		next(w, r, d)
	})
}

// notSuspended answers 403 and returns false if an account is suspended.
func (s *Server) notSuspended(w http.ResponseWriter, accountID string) bool {
	switch suspended, err := s.db.Suspended(accountID); {
	case err != nil:
		s.internalError(w, err)
		return false
	case suspended:
		s.suspendedError(w)
		return false
	}
	return true
}

// suspendedError answers 403 with "suspended": true, so apps and the web app
// can tell it from other refusals.
func (s *Server) suspendedError(w http.ResponseWriter) {
	msg := "this account is suspended"
	if contact := s.cur().Contact; contact != "" {
		msg += ": write to " + contact
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"error": msg, "suspended": true})
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, tok, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	tok = strings.TrimSpace(tok)
	return tok, tok != ""
}

func (s *Server) deviceGetClip(w http.ResponseWriter, r *http.Request, d db.Device) {
	c, ok := s.store.Get(d.AccountID)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodHead && r.URL.Query().Get("peek") == "" {
		s.db.RecordAction(d.ID, "received", c.Chars)
		s.store.Received(d.AccountID)
	}
	writeJSON(w, http.StatusOK, s.clipReply(c))
}

func (s *Server) devicePutClip(w http.ResponseWriter, r *http.Request, d db.Device) {
	_, l := s.plan(d.AccountID)
	c, ok := s.readClip(w, r, l.ClipBytes, d.AccountID, d.ID)
	if !ok {
		return
	}
	chars, size := c.Chars, c.size()
	c.From = d.ID
	if err := s.store.Put(d.AccountID, c); err != nil {
		s.storeFull(w, d.AccountID, d.ID, size)
		return
	}
	s.db.RecordAction(d.ID, "sent", chars)
	w.WriteHeader(http.StatusNoContent)
}

// storeFull answers when the server holds as many clips as its memory budget
// allows.
func (s *Server) storeFull(w http.ResponseWriter, account, from string, size int64) {
	s.problem("memory-full", "account", account, "device", from, "bytes", size)
	w.Header().Set("Retry-After", "60")
	apiError(w, http.StatusServiceUnavailable, errStoreFull.Error())
}

func (s *Server) deviceDeleteClip(w http.ResponseWriter, r *http.Request, d db.Device) {
	s.store.Clear(d.AccountID)
	s.db.RecordAction(d.ID, "cleared", 0)
	w.WriteHeader(http.StatusNoContent)
}

// deviceClaim swaps a new device's setup token (from its setup code) for its
// own token, so the setup code can't be used again once it's set up.
func (s *Server) deviceClaim(w http.ResponseWriter, r *http.Request) {
	tok, ok := bearerToken(r)
	if !ok {
		apiError(w, http.StatusUnauthorized, "send the setup code's token")
		return
	}
	var req struct {
		Install b64 `json:"install"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &req) {
		return
	}
	d, token, wrapped, err := s.db.ClaimDevice(tok, func(accountID string) []byte { return s.installID(accountID, req.Install) })
	switch {
	case errors.Is(err, db.ErrSuspended):
		s.suspendedError(w)
		return
	case errors.Is(err, db.ErrUnknownSetup):
		s.problem("setup-code-refused", "reason", "used-or-expired")
		w.Header().Set("WWW-Authenticate", `Bearer realm="ccopy"`)
		apiError(w, http.StatusUnauthorized, "this setup code was already used, or it expired: add the device again in the web UI")
		return
	case err != nil:
		s.logf("error: %v", err)
		apiError(w, http.StatusInternalServerError, "could not set the device up")
		return
	}
	// Once, though a claim may come again if its answer got lost.
	if s.cloud && s.limits.allow("claim:"+d.ID, 1, db.SetupTTL) {
		if acct, err := s.db.Account(d.AccountID); err == nil {
			s.signInMail(r, acct, d.Name, "Setup code")
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"id": d.ID, "name": d.Name, "token": token, "wrappedKey": b64(wrapped)})
}

func (s *Server) deviceInfo(w http.ResponseWriter, r *http.Request, d db.Device) {
	writeJSON(w, http.StatusOK, s.self(d, r))
}

// self is what a device learns about itself: its id and name, whether it
// reaches the server directly ("local") or through a public address such as
// a Cloudflare Tunnel ("web"), and its account's plan and limits.
func (s *Server) self(d db.Device, r *http.Request) map[string]any {
	out := map[string]any{"id": d.ID, "name": d.Name}
	if via := s.via(cleanHost(r.Host)); via != "" {
		out["via"] = via
	}
	out["plan"], out["limits"] = s.plan(d.AccountID)
	out["reports"] = true // whether to send problem reports (reports.go)
	if a, err := s.db.Account(d.AccountID); err == nil {
		out["reports"] = a.Reports
		if s.cloud {
			out["email"] = a.Email
		}
	}
	if s.cloud {
		if p, ok := s.premium(); ok {
			out["premium"] = p
		}
		// For "2 of 3 devices" next to the plan.
		if list, err := s.db.Devices(d.AccountID); err == nil {
			out["deviceCount"] = len(list)
		}
	}
	return out
}

// deviceRemove removes the device asking: an app signing out. Its token
// stops working at once, and on the Cloud its place on the plan is free.
func (s *Server) deviceRemove(w http.ResponseWriter, r *http.Request, d db.Device) {
	if err := s.db.RemoveDevice(d.AccountID, d.ID); err != nil {
		dbError(w, s.logf, err)
		return
	}
	s.logf("device removed itself: %s", s.logName(d))
	w.WriteHeader(http.StatusNoContent)
}

// via is "local" for an address in the server's own certificate, "web" for
// any other, and "" for none. The Cloud has none: every device reaches it the
// same way, so there's nothing to show.
func (s *Server) via(host string) string {
	if host == "" || s.cloud {
		return ""
	}
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.Trim(name, "[]")
	ip := net.ParseIP(name)
	for _, h := range s.localHosts {
		if strings.EqualFold(h, name) || ip != nil && ip.Equal(net.ParseIP(h)) {
			return "local"
		}
	}
	return "web"
}

// deviceRename lets a device rename itself (the web UI can rename any).
func (s *Server) deviceRename(w http.ResponseWriter, r *http.Request, d db.Device) {
	if !isJSONBody(r) {
		apiError(w, http.StatusUnsupportedMediaType, `send JSON: {"name": "..."}`)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, err := cleanName(req.Name)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	renamed, err := s.db.RenameDevice(d.AccountID, d.ID, name)
	if err != nil {
		dbError(w, s.logf, err)
		return
	}
	writeJSON(w, http.StatusOK, s.self(renamed, r))
}

// b64 is bytes as unpadded base64url in JSON (padding is accepted).
type b64 []byte

func (b b64) MarshalJSON() ([]byte, error) {
	return json.Marshal(base64.RawURLEncoding.EncodeToString(b))
}

func (b *b64) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	v, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return errors.New("not base64url")
	}
	*b = v
	return nil
}

const (
	ivSize  = 12 // AES-GCM nonce
	tagSize = 16 // AES-GCM tag, at the end of data
	// headerSize is how much who sent a clip, and when, may take (docs/protocol.md, Clips).
	headerSize = 256
)

type clipJSON struct {
	IV    b64 `json:"iv"`
	Data  b64 `json:"data"`
	Chars int `json:"chars,omitempty"`
}

// clipReply is a clip on its way to a device. Who sent it, and when, are inside
// the encrypted data, where the server can't change them.
type clipReply struct {
	clipJSON
	ExpiresIn int64 `json:"expiresIn"` // seconds left
}

func (s *Server) clipReply(c Clip) clipReply {
	return clipReply{
		clipJSON:  clipJSON{IV: c.IV, Data: c.Data, Chars: c.Chars},
		ExpiresIn: int64(s.store.ExpiresIn(c) / time.Second),
	}
}

// readClip reads and checks an encrypted clip from the request body: at
// most limit bytes of text, and its header.
// readClip reads a clip that an account's device (or "web") sends, at most
// limit bytes.
func (s *Server) readClip(w http.ResponseWriter, r *http.Request, limit int64, account, from string) (Clip, bool) {
	if !isJSONBody(r) {
		apiError(w, http.StatusUnsupportedMediaType, `send the clip as JSON: {"iv": "...", "data": "..."}`)
		return Clip{}, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, (limit+headerSize+tagSize)*4/3+1024)) // base64 and JSON overhead
	if err != nil {
		if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
			s.problem("clip-too-big", "account", account, "device", from, "limit", limit)
			tooLarge(w, limit)
			return Clip{}, false
		}
		apiError(w, http.StatusBadRequest, "could not read the request")
		return Clip{}, false
	}
	var in clipJSON
	err = json.Unmarshal(body, &in)
	clear(body)
	switch {
	case err != nil:
		apiError(w, http.StatusBadRequest, `expected JSON like {"iv": "...", "data": "..."} with base64url values`)
	case len(in.IV) != ivSize:
		apiError(w, http.StatusBadRequest, fmt.Sprintf("iv must be %d bytes", ivSize))
	case len(in.Data) <= tagSize:
		apiError(w, http.StatusBadRequest, "the clip is empty")
	case int64(len(in.Data)-headerSize-tagSize) > limit:
		s.problem("clip-too-big", "account", account, "device", from, "bytes", len(in.Data)-headerSize-tagSize, "limit", limit)
		tooLarge(w, limit)
	case in.Chars < 0 || int64(in.Chars) > limit:
		apiError(w, http.StatusBadRequest, "chars is out of range")
	default:
		return Clip{IV: in.IV, Data: in.Data, Chars: in.Chars}, true
	}
	clear(in.Data)
	return Clip{}, false
}

// tooLarge answers 413 with {"error", "limit"}.
func tooLarge(w http.ResponseWriter, limit int64) {
	writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
		"error": fmt.Sprintf("the clip is too large (max %d bytes)", limit),
		"limit": limit,
	})
}

func isJSONBody(r *http.Request) bool {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return ct == "application/json"
}

// apiError writes {"error": "..."}.
func apiError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(code)
	w.Write(buf.Bytes())
	clear(buf.Bytes())
}

// certSum is the SHA-256 of a PEM certificate (its DER), base64url; "" for none.
func certSum(certPEM []byte) string {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return ""
	}
	sum := sha256.Sum256(block.Bytes)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// caCert serves the CA certificate. It is public information: devices check it
// against the fingerprint in their setup code, people against the server log.
func (s *Server) caCert(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/x-x509-ca-cert")
	h.Set("Content-Disposition", `attachment; filename="crosscopypaste-ca.crt"`)
	h.Set("Content-Length", strconv.Itoa(len(s.caPEM)))
	w.Write(s.caPEM)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// logPath is a path as it's logged: one that could pass for something else in
// the log, such as a line of its own, is quoted.
func logPath(p string) string {
	if strings.ContainsFunc(p, func(r rune) bool { return !unicode.IsGraphic(r) || r == utf8.RuneError }) {
		return strconv.QuoteToASCII(p)
	}
	return p
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	err    error // what went wrong, for a 500 (internalError)
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// logRequests logs who called what and the outcome — never clip contents or
// headers. The web UI's own page loads and polling are left out unless they
// fail, so the log stays readable.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		quiet := r.URL.Path != "/clip" && r.URL.Path != "/device" &&
			(!strings.HasPrefix(r.URL.Path, "/api/") || r.Method == http.MethodGet)
		if rec.status >= 500 {
			kv := []any{"method", r.Method, "path", logPath(r.URL.Path), "status", rec.status}
			if rec.err != nil {
				kv = append(kv, "error", rec.err.Error())
			}
			s.problem("server-error", kv...)
		}
		if quiet && rec.status < 400 {
			return
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		s.logf("%s %s %s -> %d (%s)", host, r.Method, logPath(r.URL.Path), rec.status, time.Since(start).Round(time.Millisecond))
	})
}
