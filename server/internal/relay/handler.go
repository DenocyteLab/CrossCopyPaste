package relay

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"crosscopypaste/server/internal/clips"
	"crosscopypaste/server/internal/httpapi"
	"crosscopypaste/server/internal/store"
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
//	GET      /device this device's id, name, how it connects ("via"), plan and limits,
//	                 and what its kind of account adds (Accounts.DeviceInfo)
//	PATCH    /device rename this device: {"name": "..."} (POST works too)
//	DELETE   /device remove this device (signing out frees its place on the plan)
//	POST     /device/report  a problem report (reports.go)
//
// The kind of account adds its own (Accounts.Routes).
//
// The web UI (a session cookie, see api.go) lives under /api/, and the page
// itself is served from the embedded build (webui.go). Also public:
//
//	GET /ca.crt   the local CA, for devices that talk to the server directly
//	GET /healthz
//
// Handler serves the whole API and the web app.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	api := s.apiHandler()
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
	// Signing out frees the device's place, even when the account is suspended.
	mux.Handle("DELETE /device", s.deviceAuthEvenSuspended(s.deviceRemove))
	mux.Handle("POST /device/report", s.deviceAuth(s.deviceReport))
	mux.Handle("POST /device/key", s.deviceAuth(s.deviceKey))
	// The kind of account's device routes get only what's under /device/:
	// whatever else it registered there is never reached.
	device := http.NewServeMux()
	device.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpapi.Error(w, http.StatusNotFound, "no such API")
	})
	s.accounts.Routes(api, device)
	mux.Handle("/device/", device)

	mux.Handle("/api/", browserOnly(api))
	if s.web != nil {
		mux.Handle("/", s.web)
	}
	return s.logRequests(httpapi.SecurityHeaders(s.tooOld(mux)))
}

// deviceAuth passes the device a request's token belongs to. A suspended
// account's devices get 403, not 401: a 401 tells apps the device was
// removed, and they'd forget their sign-in.
func (s *Server) deviceAuth(next func(http.ResponseWriter, *http.Request, store.Device)) http.Handler {
	return s.deviceAuthFor(next, false)
}

// deviceAuthEvenSuspended is deviceAuth that lets a suspended account through.
func (s *Server) deviceAuthEvenSuspended(next func(http.ResponseWriter, *http.Request, store.Device)) http.Handler {
	return s.deviceAuthFor(next, true)
}

func (s *Server) deviceAuthFor(next func(http.ResponseWriter, *http.Request, store.Device), evenSuspended bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, err := store.Device{}, store.ErrNotFound
		if tok, ok := httpapi.BearerToken(r); ok {
			d, err = s.db.AuthenticateDevice(tok, httpapi.CleanApp(r.Header.Get("X-Ccopy-App")), httpapi.CleanHost(r.Host))
		}
		if errors.Is(err, store.ErrNotFound) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="ccopy"`)
			httpapi.Error(w, http.StatusUnauthorized, "this device isn't set up, or was revoked: add it again in the web UI")
			return
		}
		if err != nil {
			// Not "revoked": apps forget their setup on a 401, and the token
			// may be good. They try again later.
			s.unavailable(w, err)
			return
		}
		if !evenSuspended && !s.allowed(w, d.AccountID) {
			return
		}
		next(w, r, d)
	})
}

// allowed answers 403 (or 500) and returns false unless the account may do
// what it asks (Accounts.Allowed).
func (s *Server) allowed(w http.ResponseWriter, accountID string) bool {
	if err := s.accounts.Allowed(accountID); err != nil {
		s.Refuse(w, err)
		return false
	}
	return true
}

func (s *Server) deviceGetClip(w http.ResponseWriter, r *http.Request, d store.Device) {
	if s.unchanged(w, r, d.AccountID) {
		return
	}
	c, ok := s.clips.Get(d.AccountID)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodHead && r.URL.Query().Get("peek") == "" {
		s.db.RecordAction(d.ID, "received", c.Chars)
		s.clips.Received(d.AccountID)
	}
	httpapi.WriteJSON(w, http.StatusOK, s.clipReply(c))
}

func (s *Server) devicePutClip(w http.ResponseWriter, r *http.Request, d store.Device) {
	c, ok := s.readClip(w, r, s.accounts.Plan(d.AccountID).ClipBytes, d.AccountID, d.ID)
	if !ok {
		return
	}
	chars, size := c.Chars, c.Size()
	c.From = d.ID
	if err := s.clips.Put(d.AccountID, c); err != nil {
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
	httpapi.Error(w, http.StatusServiceUnavailable, clips.ErrFull.Error())
}

func (s *Server) deviceDeleteClip(w http.ResponseWriter, r *http.Request, d store.Device) {
	s.clips.Clear(d.AccountID)
	s.db.RecordAction(d.ID, "cleared", 0)
	w.WriteHeader(http.StatusNoContent)
}

// ClaimSize is how long the value an app claims a setup code with is.
const ClaimSize = 32

// deviceClaim swaps a new device's setup token (from its setup code) for its
// own token, so the setup code can't be used again once it's set up.
func (s *Server) deviceClaim(w http.ResponseWriter, r *http.Request) {
	tok, ok := httpapi.BearerToken(r)
	if !ok {
		httpapi.Error(w, http.StatusUnauthorized, "send the setup code's token")
		return
	}
	var req struct {
		Install httpapi.B64 `json:"install"`
		// Claim: random, made by the app for this code. Claiming again (the
		// answer got lost) takes the same; another app's claim is refused.
		Claim httpapi.B64 `json:"claim"`
	}
	if !httpapi.ReadJSON(w, r, &req) {
		return
	}
	if len(req.Claim) != ClaimSize {
		httpapi.Error(w, http.StatusBadRequest, "this app is too old for the server: update it")
		return
	}
	d, token, wrapped, err := s.db.ClaimDevice(tok, req.Claim, s.accounts.Allowed, func(accountID string) []byte { return s.installID(accountID, req.Install) })
	switch {
	case isRefusal(err):
		s.Refuse(w, err)
		return
	case errors.Is(err, store.ErrClaimedElsewhere):
		// Someone else claimed this code first: perhaps they copied it.
		s.problem("setup-code-refused", "reason", "claimed-by-another-app", "account", d.AccountID)
		httpapi.Error(w, http.StatusConflict, "this setup code was already used by another app: if that wasn't you, remove that device and change your password or secret")
		return
	case errors.Is(err, store.ErrUnknownSetup):
		// Once a minute for each address at most: scanners and floods don't
		// fill the log (the request's own line says how many more).
		if s.refusals.first(clientHost(r), http.StatusUnauthorized, s.now()) {
			s.problem("setup-code-refused", "reason", "used-or-expired")
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="ccopy"`)
		httpapi.Error(w, http.StatusUnauthorized, "this setup code was already used, or it expired: add the device again in the web UI")
		return
	case err != nil:
		s.logf("error: %v", err)
		httpapi.Error(w, http.StatusInternalServerError, "could not set the device up")
		return
	}
	// Once, though a claim may come again if its answer got lost.
	if s.limits.Allow("claim:"+d.ID, 1, store.SetupTTL) {
		if acct, err := s.db.Account(d.AccountID); err == nil {
			s.accounts.SignedIn(r, acct, d.Name, "Setup code")
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"id": d.ID, "name": d.Name, "token": token, "wrappedKey": httpapi.B64(wrapped)})
}

func (s *Server) deviceInfo(w http.ResponseWriter, r *http.Request, d store.Device) {
	httpapi.WriteJSON(w, http.StatusOK, s.self(d, r))
}

// self is what a device learns about itself: its id and name, whether it
// reaches the server directly ("local") or through a public address such as
// a Cloudflare Tunnel ("web"), its account's plan and limits, and what its
// kind of account adds.
func (s *Server) self(d store.Device, r *http.Request) map[string]any {
	out := map[string]any{"id": d.ID, "name": d.Name}
	if via := s.via(httpapi.CleanHost(r.Host)); via != "" {
		out["via"] = via
	}
	p := s.accounts.Plan(d.AccountID)
	out["plan"], out["limits"] = p.Name, p.Limits
	out["reports"] = true // whether to send problem reports (reports.go)
	if a, err := s.db.Account(d.AccountID); err == nil {
		out["reports"] = a.Reports
	}
	s.accounts.DeviceInfo(d, out)
	return out
}

// deviceRemove removes the device asking: an app signing out. Its token
// stops working at once, and its place on the plan is free.
func (s *Server) deviceRemove(w http.ResponseWriter, r *http.Request, d store.Device) {
	if err := s.db.RemoveDevice(d.AccountID, d.ID); err != nil {
		dbError(w, s.logf, err)
		return
	}
	s.logf("device removed itself: %s", s.logName(d))
	w.WriteHeader(http.StatusNoContent)
}

// via is "local" for an address in the server's own certificate, "web" for
// any other, and "" for none. A shared server has none: every device reaches
// it the same way, so there's nothing to show.
func (s *Server) via(host string) string {
	if host == "" || s.policy.Shared {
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
func (s *Server) deviceRename(w http.ResponseWriter, r *http.Request, d store.Device) {
	if !httpapi.IsJSON(r) {
		httpapi.Error(w, http.StatusUnsupportedMediaType, `send JSON: {"name": "..."}`)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !httpapi.ReadJSON(w, r, &req) {
		return
	}
	name, err := httpapi.CleanName(req.Name)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	renamed, err := s.db.RenameDevice(d.AccountID, d.ID, name)
	if err != nil {
		dbError(w, s.logf, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, s.self(renamed, r))
}

const (
	IVSize  = 12 // AES-GCM nonce
	TagSize = 16 // AES-GCM tag, at the end of data
	// HeaderSize is how much who sent a clip, and when, may take (docs/protocol.md, Clips).
	HeaderSize = 256
)

// ClipJSON is an encrypted clip as the API carries it.
type ClipJSON struct {
	IV    httpapi.B64 `json:"iv"`
	Data  httpapi.B64 `json:"data"`
	Chars int         `json:"chars,omitempty"`
}

// ClipReply is a clip on its way to a device. Who sent it, and when, are inside
// the encrypted data, where the server can't change them.
type ClipReply struct {
	ClipJSON
	ExpiresIn int64 `json:"expiresIn"` // seconds left
}

// unchanged answers {"unchanged": true, "expiresIn"} when the asker has the
// account's waiting clip already (?have= its iv), instead of sending all of it
// again (nor copying it): for pages and apps that check every few seconds.
func (s *Server) unchanged(w http.ResponseWriter, r *http.Request, account string) bool {
	have := r.URL.Query().Get("have")
	if have == "" {
		return false
	}
	iv, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(have, "="))
	if err != nil {
		return false
	}
	left, ok := s.clips.Unchanged(account, iv)
	if !ok {
		return false
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"unchanged": true, "expiresIn": int64(left / time.Second)})
	return true
}

func (s *Server) clipReply(c clips.Clip) ClipReply {
	return ClipReply{
		ClipJSON:  ClipJSON{IV: c.IV, Data: c.Data, Chars: c.Chars},
		ExpiresIn: int64(s.clips.ExpiresIn(c) / time.Second),
	}
}

// readClip reads and checks an encrypted clip that an account's device (or
// "web") sends: at most limit bytes of text, and its header.
func (s *Server) readClip(w http.ResponseWriter, r *http.Request, limit int64, account, from string) (clips.Clip, bool) {
	if !httpapi.IsJSON(r) {
		httpapi.Error(w, http.StatusUnsupportedMediaType, `send the clip as JSON: {"iv": "...", "data": "..."}`)
		return clips.Clip{}, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, (limit+HeaderSize+TagSize)*4/3+1024)) // base64 and JSON overhead
	if err != nil {
		if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
			s.problem("clip-too-big", "account", account, "device", from, "limit", limit)
			s.tooLarge(w, limit)
			return clips.Clip{}, false
		}
		httpapi.Error(w, http.StatusBadRequest, "could not read the request")
		return clips.Clip{}, false
	}
	var in ClipJSON
	err = json.Unmarshal(body, &in)
	clear(body)
	switch {
	case err != nil:
		httpapi.Error(w, http.StatusBadRequest, `expected JSON like {"iv": "...", "data": "..."} with base64url values`)
	case len(in.IV) != IVSize:
		httpapi.Error(w, http.StatusBadRequest, fmt.Sprintf("iv must be %d bytes", IVSize))
	case len(in.Data) <= TagSize:
		httpapi.Error(w, http.StatusBadRequest, "the clip is empty")
	case int64(len(in.Data)-HeaderSize-TagSize) > limit:
		s.problem("clip-too-big", "account", account, "device", from, "bytes", len(in.Data)-HeaderSize-TagSize, "limit", limit)
		s.tooLarge(w, limit)
	case in.Chars < 0 || int64(in.Chars) > limit:
		httpapi.Error(w, http.StatusBadRequest, "chars is out of range")
	default:
		return clips.Clip{IV: in.IV, Data: in.Data, Chars: in.Chars}, true
	}
	clear(in.Data)
	return clips.Clip{}, false
}

// tooLarge answers 413 with {"error", "limit"}: the limit in words, as every
// app says it, and in bytes.
func (s *Server) tooLarge(w http.ResponseWriter, limit int64) {
	whose := "your server"
	if s.policy.Shared {
		whose = "your plan"
	}
	httpapi.WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
		"error": fmt.Sprintf("this clip is too long for %s, which takes clips of up to %s", whose, ClipWords(limit)),
		"limit": limit,
	})
}

// ClipWords is how much text a clip size holds, in words people understand:
// "about 2,500 words" for 16 KiB. The same as the apps' (a word and its space
// take about six bytes), rounded down to a round figure.
func ClipWords(bytes int64) string {
	n := float64(bytes) / 6
	best := int64(0)
	if n >= 1 {
		mag := int64(1)
		for float64(mag*10) <= n {
			mag *= 10
		}
		for _, f := range []float64{1, 1.5, 2, 2.5, 3, 4, 5, 6, 7.5, 8} {
			if v := int64(f * float64(mag)); float64(v) <= n && v > best {
				best = v
			}
		}
	}
	digits := strconv.FormatInt(best, 10)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return "about " + digits + " words"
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

// logPath is a path as it's logged: one that could pass for something else in
// the log, such as a line of its own, is quoted.
func logPath(p string) string {
	// Quoted when it holds a space too: words of its own after the method
	// could pass for more of the line (account=…, count=…).
	if strings.ContainsFunc(p, func(r rune) bool { return !unicode.IsGraphic(r) || unicode.IsSpace(r) || r == utf8.RuneError }) {
		return strconv.QuoteToASCII(p)
	}
	return p
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	err    error // what went wrong, for a 500 (InternalError)
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// logRequests logs who called what and the outcome — never clip contents or
// headers, and on a shared server (Policy.Shared) not the address either. The web UI's own page loads and polling are left out unless they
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
		host := clientHost(r)
		more := ""
		if rec.status >= 400 && rec.status < 500 {
			// Refusals: one line a minute for each address and answer, with how
			// many more there were, so a flood can't fill the disk.
			n, ok := s.refusals.log(host, rec.status, s.now())
			if !ok {
				return
			}
			if n > 0 {
				more = fmt.Sprintf(", and %d more like it in the minute before", n)
			}
		}
		who := host + " "
		if s.policy.Shared {
			// A server for many people's accounts keeps nobody's address:
			// what a request was, not who sent it.
			who = ""
		}
		s.logf("%s%s %s -> %d (%s%s)", who, logMethod(r.Method), logPath(r.URL.Path), rec.status, time.Since(start).Round(time.Millisecond), more)
	})
}

// logMethod is a request's method for the log: HTTP's own, or OTHER. Go
// takes any word as a method, and on a shared server a request line starts
// with it: "problem" would make the line read as a problem line (the Cloud's
// Issues page).
func logMethod(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return m
	}
	return "OTHER"
}

func clientHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// refusals counts refused requests for the log, by address and answer, a
// minute at a time.
type refusals struct {
	mu sync.Mutex
	m  *httpapi.Recent[refusalCount]
}

type refusalCount struct {
	minute int64 // the minute the last line was written in
	since  int   // refused since then, not written
	first  int64 // the minute first() last said yes in
}

func (f *refusals) get(key string) refusalCount {
	if f.m == nil {
		f.m = httpapi.NewRecent[refusalCount](10_000)
	}
	c, _ := f.m.Get(key)
	return c
}

// log says whether to write a refusal's line now, and how many weren't
// written since the last one.
func (f *refusals) log(host string, status int, now time.Time) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := host + "|" + strconv.Itoa(status)
	c, minute := f.get(key), now.Unix()/60
	if c.minute == minute {
		c.since++
		f.m.Set(key, c)
		return 0, false
	}
	n := c.since
	c.minute, c.since = minute, 0
	f.m.Set(key, c)
	return n, true
}

// first says yes once a minute for an address and answer: for the problem
// lines that come with some refusals.
func (f *refusals) first(host string, status int, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := host + "|" + strconv.Itoa(status)
	c, minute := f.get(key), now.Unix()/60
	if c.first == minute {
		return false
	}
	c.first = minute
	f.m.Set(key, c)
	return true
}
