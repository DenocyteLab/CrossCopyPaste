package relay

import (
	"errors"
	"slices"
	"sync"
	"time"
)

// Clip is one encrypted piece of text. The server can't read it: Data is
// AES-256-GCM ciphertext (with its tag) under a key only the owner's devices
// hold, and IV its nonce. Chars is the text's length as the sender reported
// it, for the device list.
type Clip struct {
	IV    []byte
	Data  []byte
	Chars int
	At    time.Time
	From  string // the device that sent it (its ID), or "web": for the log
}

func (c *Clip) size() int64 { return int64(len(c.IV) + len(c.Data)) }

// errStoreFull means taking a clip would go over the memory budget.
var errStoreFull = errors.New("the server is busy: try again in a minute")

// Store holds at most one clip per account, in memory only. A clip is
// dropped when it is replaced, cleared, or its TTL passes; its bytes are
// overwritten when dropped. All the clips together stay within a memory
// budget, so a busy server can't run out of memory.
type Store struct {
	mu     sync.Mutex
	ttl    time.Duration
	budget int64 // bytes for all clips together; 0 = no limit
	now    func() time.Time
	slots  map[string]*slot // account ID -> its clip
	used   int64            // bytes held now
	sent   int64            // clips taken since the server started
	// expired, if set, hears of each clip that ran out before any device
	// received it.
	expired func(account, from string, bytes int64)
}

type slot struct {
	clip     *Clip
	timer    *time.Timer
	received bool // a device has had it
}

func NewStore(ttl time.Duration, budget int64) *Store {
	return &Store{ttl: ttl, budget: budget, now: time.Now, slots: map[string]*slot{}}
}

// SetLimits changes how long clips wait, and how many bytes they may take
// together (0 = no limit). A clip already waiting goes at the shorter of the
// two times: when the wait gets shorter, the clips already older than it go
// at once, freeing their memory, and the rest when it ends.
func (s *Store) SetLimits(ttl time.Duration, budget int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	shorter := ttl < s.ttl
	s.ttl, s.budget = ttl, budget
	if !shorter {
		return
	}
	now := s.now()
	for account, sl := range s.slots {
		left := ttl - now.Sub(sl.clip.At)
		if left <= 0 {
			s.expireLocked(account)
			continue
		}
		sl.timer.Stop()
		sl.timer = s.expireAfter(account, sl.clip, left)
	}
}

// expireAfter drops an account's clip c after d, if it's still the one
// waiting then.
func (s *Store) expireAfter(account string, c *Clip, d time.Duration) *time.Timer {
	return time.AfterFunc(d, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if now := s.slots[account]; now != nil && now.clip == c {
			s.expireLocked(account)
		}
	})
}

// Put replaces an account's clip. The store takes ownership of c's slices.
// errStoreFull means the server is holding as much as its budget allows (the
// old clip is gone either way: it was being replaced).
func (s *Store) Put(account string, c Clip) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked(account)
	if s.budget > 0 && s.used+c.size() > s.budget {
		clear(c.IV)
		clear(c.Data)
		return errStoreFull
	}
	c.At = s.now()
	cur := &c
	sl := &slot{clip: cur}
	s.slots[account] = sl
	s.used += cur.size()
	s.sent++
	sl.timer = s.expireAfter(account, cur, s.ttl)
	return nil
}

// Get returns a copy of an account's clip, or false if there is none.
func (s *Store) Get(account string) (Clip, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sl := s.slots[account]
	if sl == nil {
		return Clip{}, false
	}
	if s.now().Sub(sl.clip.At) >= s.ttl {
		s.expireLocked(account)
		return Clip{}, false
	}
	c := *sl.clip
	c.IV = slices.Clone(sl.clip.IV)
	c.Data = slices.Clone(sl.clip.Data)
	return c, true
}

// Received notes that a device has had an account's clip, so it didn't run
// out unreceived.
func (s *Store) Received(account string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sl := s.slots[account]; sl != nil {
		sl.received = true
	}
}

// Stats is how many clips are waiting, the bytes they take, the budget, and
// how many clips were sent since the server started.
func (s *Store) Stats() (clips int, used, budget, sent int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.slots), s.used, s.budget, s.sent
}

// expireLocked drops a clip whose time ran out, telling expired if no
// device had it.
func (s *Store) expireLocked(account string) {
	if sl := s.slots[account]; sl != nil && !sl.received && s.expired != nil {
		s.expired(account, sl.clip.From, sl.clip.size())
	}
	s.clearLocked(account)
}

// ExpiresIn is how long c has left.
func (s *Store) ExpiresIn(c Clip) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return max(0, s.ttl-s.now().Sub(c.At))
}

// Clear drops an account's clip, if any.
func (s *Store) Clear(account string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked(account)
}

// ClearAll drops every clip.
func (s *Store) ClearAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for account := range s.slots {
		s.clearLocked(account)
	}
}

func (s *Store) clearLocked(account string) {
	sl := s.slots[account]
	if sl == nil {
		return
	}
	sl.timer.Stop()
	s.used -= sl.clip.size()
	clear(sl.clip.IV)
	clear(sl.clip.Data)
	delete(s.slots, account)
}
