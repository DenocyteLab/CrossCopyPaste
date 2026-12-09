package httpapi

// Recent is a map with a hard limit: when it's full, what was set longest ago
// goes first, about half of it at a time. However many keys a flood brings, it
// takes no more memory, and no more time.
//
// A key set with Keep isn't pushed out by new keys: one that has reached a
// limit, so that a flood of other keys can't make it forget the limit. Only
// so many can be kept; Sweep drops those that are done with.
type Recent[V any] struct {
	half     int
	cur, old map[string]V
	kept     map[string]V
	keepMax  int
}

// NewRecent makes one that holds about limit keys, and up to a tenth as many
// kept ones besides.
func NewRecent[V any](limit int) *Recent[V] {
	return &Recent[V]{half: limit / 2, cur: map[string]V{}, kept: map[string]V{}, keepMax: max(limit/10, 1)}
}

func (m *Recent[V]) Get(key string) (V, bool) {
	if v, ok := m.kept[key]; ok {
		return v, true
	}
	v, ok := m.cur[key]
	if !ok {
		v, ok = m.old[key]
	}
	return v, ok
}

func (m *Recent[V]) Set(key string, v V) {
	if _, ok := m.kept[key]; ok {
		m.kept[key] = v
		return
	}
	if _, ok := m.cur[key]; !ok && len(m.cur) >= m.half {
		m.old, m.cur = m.cur, map[string]V{}
	}
	m.cur[key] = v
}

// Keep sets a key that new keys can't push out, until it's deleted or swept.
// It's false when too many are kept already: then the key is only Set.
func (m *Recent[V]) Keep(key string, v V) bool {
	if _, ok := m.kept[key]; !ok && len(m.kept) >= m.keepMax {
		m.Set(key, v)
		return false
	}
	delete(m.cur, key)
	delete(m.old, key)
	m.kept[key] = v
	return true
}

// Sweep drops the kept keys that done says are done with.
func (m *Recent[V]) Sweep(done func(V) bool) {
	for k, v := range m.kept {
		if done(v) {
			delete(m.kept, k)
		}
	}
}

func (m *Recent[V]) Delete(key string) {
	delete(m.kept, key)
	delete(m.cur, key)
	delete(m.old, key)
}

func (m *Recent[V]) Len() int { return len(m.kept) + len(m.cur) + len(m.old) }
