package relay

// recent is a map with a hard limit: when it's full, what was set longest ago
// goes first, about half of it at a time. However many keys a flood brings, it
// takes no more memory, and no more time.
type recent[V any] struct {
	half     int
	cur, old map[string]V
}

func newRecent[V any](limit int) *recent[V] {
	return &recent[V]{half: limit / 2, cur: map[string]V{}}
}

func (m *recent[V]) get(key string) (V, bool) {
	v, ok := m.cur[key]
	if !ok {
		v, ok = m.old[key]
	}
	return v, ok
}

func (m *recent[V]) set(key string, v V) {
	if _, ok := m.cur[key]; !ok && len(m.cur) >= m.half {
		m.old, m.cur = m.cur, map[string]V{}
	}
	m.cur[key] = v
}

func (m *recent[V]) delete(key string) {
	delete(m.cur, key)
	delete(m.old, key)
}

func (m *recent[V]) len() int { return len(m.cur) + len(m.old) }
