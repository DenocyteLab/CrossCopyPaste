package httpapi

import (
	"fmt"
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
