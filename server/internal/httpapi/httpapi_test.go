package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRecentIsBounded(t *testing.T) {
	m := NewRecent[int](100)
	for i := range 10_000 {
		m.Set(fmt.Sprint(i), i)
		if m.Len() > 100 {
			t.Fatalf("%d kept", m.Len())
		}
	}
	if v, ok := m.Get("9999"); !ok || v != 9999 {
		t.Fatal("the newest is gone")
	}
	if _, ok := m.Get("0"); ok {
		t.Fatal("the oldest is there")
	}
	m.Delete("9999")
	if _, ok := m.Get("9999"); ok {
		t.Fatal("deleted, and still there")
	}
}

func TestClientIP(t *testing.T) {
	for addr, want := range map[string]string{
		"203.0.113.7:1234":         "203.0.113.7",
		"[::ffff:203.0.113.7]:1":   "203.0.113.7",
		"[2001:db8:1:2:3:4:5:6]:1": "2001:db8:1:2::/64",
		"[2001:db8:1:2:ffff::]:1":  "2001:db8:1:2::/64",
		"[fe80::1%eth0]:1":         "fe80::/64",
		"odd":                      "odd",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		if got := ClientIP(r); got != want {
			t.Errorf("%s: %q, want %q", addr, got, want)
		}
	}
}

// Rotating through the /64s of one /56 or /48 doesn't get past the limits:
// each wider block has its own, larger one. IPv4 counts as before.
func TestAllowFrom(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(func() time.Time { return now })
	from := func(addr string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		return r
	}
	if got := ClientNetworks(from("[2001:db8:1:2:3:4:5:6]:1")); len(got) != 3 || got[1] != "2001:db8:1::/56" || got[2] != "2001:db8:1::/48" {
		t.Fatalf("networks: %v", got)
	}
	if got := ClientNetworks(from("203.0.113.7:1")); len(got) != 1 || got[0] != "203.0.113.7" {
		t.Fatalf("IPv4: %v", got)
	}
	// One request each from many /64s of one /56: 16 × 2 allowed, then not.
	count := func(n int, addr func(i int) string) (allowed int) {
		for i := range n {
			if l.AllowFrom("x", from(addr(i)), 2, time.Minute) {
				allowed++
			}
		}
		return allowed
	}
	if got := count(40, func(i int) string { return fmt.Sprintf("[2001:db8:5:%x::1]:1", i) }); got != 32 {
		t.Errorf("from one /56: %d allowed, want 32", got)
	}
	// From 40 /64s in each of 20 /56s of one /48: 32 a /56 get through, and
	// the /48 stops them at 256 × 2.
	if got := count(800, func(i int) string { return fmt.Sprintf("[2001:db8:1:%x::1]:1", i/40<<8|i%40) }); got != 512 {
		t.Errorf("from one /48: %d allowed, want 512", got)
	}
	// Another /48, and IPv4, are counted apart.
	if !l.AllowFrom("x", from("[2001:db8:2::1]:1"), 2, time.Minute) || !l.AllowFrom("x", from("203.0.113.7:1"), 2, time.Minute) {
		t.Error("another network was refused")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(func() time.Time { return now })
	for range 3 {
		if !l.Allow("k", 3, time.Minute) {
			t.Fatal("refused within the limit")
		}
	}
	if l.Allow("k", 3, time.Minute) {
		t.Fatal("allowed over the limit")
	}
	if !l.Allow("other", 3, time.Minute) {
		t.Fatal("another key was held up")
	}
	now = now.Add(time.Minute)
	if !l.Allow("k", 3, time.Minute) {
		t.Fatal("still refused after the window")
	}
}
