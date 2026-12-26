package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// Limiter counts requests per key (an IP address, an email address) in
// windows of time, and says when there have been too many.
type Limiter struct {
	mu   sync.Mutex
	now  func() time.Time
	hits *Recent[hits]
}

type hits struct {
	n      int
	since  time.Time
	window time.Duration
}

const maxLimiterKeys = 100_000

// NewLimiter starts counting, with now as the clock.
func NewLimiter(now func() time.Time) *Limiter {
	return &Limiter{now: now, hits: NewRecent[hits](maxLimiterKeys)}
}

// Allow records a request for key and reports whether it's within n per
// window.
func (l *Limiter) Allow(key string, n int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	h, ok := l.hits.Get(key)
	if !ok || now.Sub(h.since) >= window {
		if ok {
			l.hits.Delete(key) // kept, perhaps: it isn't any more
		}
		h = hits{since: now, window: window}
	}
	if h.n >= n {
		return false
	}
	h.n++
	if h.n < n {
		l.hits.Set(key, h)
		return true
	}
	// At its limit: kept until its window ends, so a flood of other keys
	// can't make the limiter forget it.
	if !l.hits.Keep(key, h) {
		l.hits.Sweep(func(x hits) bool { return now.Sub(x.since) >= x.window })
		l.hits.Keep(key, h)
	}
	return true
}

// AllowFrom is Allow for where a request came from: n in window for its
// address (ClientIP), and for IPv6 also 4 times that for the /56 around it
// and 16 times for the /48 (ClientNetworks). One client is often given a /56
// or a /48 whole, and with it hundreds or thousands of /64s to go through;
// but a mobile network gives each phone its own /64, and many people's phones
// share a /48, so the wider blocks get room for several. Not more: its
// callers guard what can be guessed (a password, a promo code), and the /48
// is the only brake on guessing spread over its /64s.
func (l *Limiter) AllowFrom(name string, r *http.Request, n int, window time.Duration) bool {
	for i, network := range ClientNetworks(r) {
		if !l.Allow(name+":"+network, n*[]int{1, 4, 16}[i], window) {
			return false
		}
	}
	return true
}

// ClientNetworks are the address blocks a request counts against: its
// address (ClientIP: an IPv4 address, or an IPv6 /64), then for IPv6 the /56
// and the /48 around it.
func ClientNetworks(r *http.Request) []string {
	own := ClientIP(r)
	p, err := netip.ParsePrefix(own)
	if err != nil || !p.Addr().Is6() {
		return []string{own}
	}
	out := []string{own}
	for _, bits := range []int{56, 48} {
		if wider, err := p.Addr().Prefix(bits); err == nil {
			out = append(out, wider.String())
		}
	}
	return out
}

// ClientIP is the address a request came from. An IPv6 address counts as its
// /64, the least that one client has to itself.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if ip = ip.Unmap().WithZone(""); ip.Is6() {
		if p, err := ip.Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip.String()
}

// TooManyRequests answers 429, to try again after retry.
func TooManyRequests(w http.ResponseWriter, retry time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(retry/time.Second)))
	Error(w, http.StatusTooManyRequests, "too many tries: wait a moment and try again")
}
