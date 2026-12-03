package relay

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func newTestStore(ttl time.Duration) (*Store, *fakeClock) {
	clk := newClock()
	s := NewStore(ttl, 0)
	s.now = clk.now
	return s, clk
}

func testClip(data string) Clip {
	return Clip{IV: bytes.Repeat([]byte{1}, ivSize), Data: []byte(data), Chars: len(data), FromID: "d1", From: "laptop"}
}

func wiped(b []byte) bool { return bytes.Equal(b, make([]byte, len(b))) }

func TestStorePutGet(t *testing.T) {
	s, clk := newTestStore(time.Hour)
	if _, ok := s.Get("a"); ok {
		t.Fatal("new store should be empty")
	}
	if err := s.Put("a", testClip("ciphertext")); err != nil {
		t.Fatal(err)
	}
	c, ok := s.Get("a")
	if !ok || string(c.Data) != "ciphertext" || c.From != "laptop" || c.FromID != "d1" || c.Chars != 10 || !c.At.Equal(clk.t) {
		t.Fatalf("got %+v ok=%v", c, ok)
	}
}

func TestStoreKeepsAccountsApart(t *testing.T) {
	s, _ := newTestStore(time.Hour)
	s.Put("a", testClip("for a"))
	if _, ok := s.Get("b"); ok {
		t.Fatal("b got a's clip")
	}
	s.Put("b", testClip("for b"))
	s.Clear("b")
	if c, ok := s.Get("a"); !ok || string(c.Data) != "for a" {
		t.Fatalf("clearing b's clip touched a's: %+v %v", c, ok)
	}
	s.ClearAll()
	if _, ok := s.Get("a"); ok {
		t.Fatal("a clip survived ClearAll")
	}
	if s.used != 0 || len(s.slots) != 0 {
		t.Fatalf("after ClearAll: %d bytes in %d slots", s.used, len(s.slots))
	}
}

func TestStoreGetReturnsCopy(t *testing.T) {
	s, _ := newTestStore(time.Hour)
	s.Put("a", testClip("abc"))
	c, _ := s.Get("a")
	clear(c.Data)
	clear(c.IV)
	if c2, _ := s.Get("a"); string(c2.Data) != "abc" || c2.IV[0] != 1 {
		t.Fatalf("stored clip was modified through a returned copy: %+v", c2)
	}
}

func TestStoreReplaceWipesOldClip(t *testing.T) {
	s, _ := newTestStore(time.Hour)
	old := testClip("secret")
	s.Put("a", old)
	s.Put("a", testClip("new"))
	if !wiped(old.Data) || !wiped(old.IV) {
		t.Fatalf("old clip not wiped: %+v", old)
	}
	if c, _ := s.Get("a"); string(c.Data) != "new" {
		t.Fatalf("got %q", c.Data)
	}
}

func TestStoreClear(t *testing.T) {
	s, _ := newTestStore(time.Hour)
	c := testClip("gone")
	s.Put("a", c)
	s.Clear("a")
	if _, ok := s.Get("a"); ok {
		t.Fatal("clip survived Clear")
	}
	if !wiped(c.Data) {
		t.Fatal("cleared clip not wiped")
	}
}

func TestStoreBudget(t *testing.T) {
	s, _ := newTestStore(time.Hour)
	s.budget = 3 * int64(ivSize+100)
	clip := func() Clip { return testClip(string(bytes.Repeat([]byte{'x'}, 100))) }
	for _, acct := range []string{"a", "b", "c"} {
		if err := s.Put(acct, clip()); err != nil {
			t.Fatalf("%s: %v", acct, err)
		}
	}
	over := clip()
	if err := s.Put("d", over); !errors.Is(err, errStoreFull) {
		t.Fatalf("over the budget: %v", err)
	}
	if !wiped(over.Data) {
		t.Fatal("a refused clip wasn't wiped")
	}
	// Replacing a clip frees its room first.
	if err := s.Put("a", clip()); err != nil {
		t.Fatalf("replacing within the budget: %v", err)
	}
	s.Clear("b")
	if err := s.Put("d", clip()); err != nil {
		t.Fatalf("after one was cleared: %v", err)
	}
	if s.used != 3*int64(ivSize+100) {
		t.Fatalf("used = %d", s.used)
	}
}

func TestStoreExpiry(t *testing.T) {
	s, clk := newTestStore(10 * time.Minute)
	s.Put("a", testClip("x"))
	c, _ := s.Get("a")
	clk.advance(4 * time.Minute)
	if left, ok := s.ExpiresIn(c); !ok || left != 6*time.Minute {
		t.Fatalf("ExpiresIn = %v %v", left, ok)
	}
	clk.advance(6 * time.Minute)
	if _, ok := s.Get("a"); ok {
		t.Fatal("clip outlived its TTL")
	}
	if s.used != 0 {
		t.Fatalf("an expired clip still counts: %d bytes", s.used)
	}
}

func TestStoreExpiryTimerWipes(t *testing.T) {
	s := NewStore(20*time.Millisecond, 0)
	c := testClip("short-lived")
	s.Put("a", c)
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		gone := s.slots["a"] == nil && s.used == 0
		s.mu.Unlock()
		if gone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expired clip was not dropped by the timer")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !wiped(c.Data) {
		t.Fatal("expired clip was not wiped")
	}
}

func TestStoreNoTTL(t *testing.T) {
	s, clk := newTestStore(0)
	s.Put("a", testClip("forever"))
	clk.advance(1000 * time.Hour)
	c, ok := s.Get("a")
	if !ok {
		t.Fatal("clip expired with TTL 0")
	}
	if _, ok := s.ExpiresIn(c); ok {
		t.Fatal("ExpiresIn should report no expiry")
	}
}
