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
}

type slot struct {
	clip  *Clip
	timer *time.Timer
}

func NewStore(ttl time.Duration, budget int64) *Store {
	return &Store{ttl: ttl, budget: budget, now: time.Now, slots: map[string]*slot{}}
}

// SetLimits changes how long clips wait, and how many bytes they may take
// together (0 = no limit), for clips put from now on. A clip already
// waiting goes at the shorter of the two times.
func (s *Store) SetLimits(ttl time.Duration, budget int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ttl, s.budget = ttl, budget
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
	sl.timer = time.AfterFunc(s.ttl, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if now := s.slots[account]; now != nil && now.clip == cur {
			s.clearLocked(account)
		}
	})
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
		s.clearLocked(account)
		return Clip{}, false
	}
	c := *sl.clip
	c.IV = slices.Clone(sl.clip.IV)
	c.Data = slices.Clone(sl.clip.Data)
	return c, true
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
