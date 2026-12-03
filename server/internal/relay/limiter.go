package relay

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// limiter counts requests per key (an IP address, an email address) in
// windows of time, and says when there have been too many.
type limiter struct {
	mu   sync.Mutex
	now  func() time.Time
	hits *recent[hits]
}

type hits struct {
	n     int
	since time.Time
}

const maxLimiterKeys = 100_000

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, hits: newRecent[hits](maxLimiterKeys)}
}

// allow records a request for key and reports whether it's within n per
// window.
func (l *limiter) allow(key string, n int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	h, ok := l.hits.get(key)
	if !ok || now.Sub(h.since) >= window {
		h = hits{since: now}
	}
	if h.n >= n {
		return false
	}
	h.n++
	l.hits.set(key, h)
	return true
}

// clientIP is the address a request came from. An IPv6 address counts as its
// /64, the least that one client has to itself.
func clientIP(r *http.Request) string {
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

func tooManyRequests(w http.ResponseWriter, retry time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(retry/time.Second)))
	apiError(w, http.StatusTooManyRequests, "too many tries: wait a moment and try again")
}
