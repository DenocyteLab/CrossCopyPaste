package relay

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"crosscopypaste/server/internal/clips"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func newTestStore(ttl time.Duration) (*clips.Store, *fakeClock) {
	clk := newClock()
	return clips.New(ttl, 0, clk.now), clk
}

// logBuffer keeps what the server logs, for tests. Safe from any goroutine:
// emails are sent, and clips expire, in the background.
type logBuffer struct {
	mu    sync.Mutex
	lines []string
}

func (l *logBuffer) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

// all is a copy of the lines so far.
func (l *logBuffer) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

func (l *logBuffer) String() string { return strings.Join(l.all(), "\n") }

var setupCodeLine = regexp.MustCompile(`Setup code: (\d{4})-(\d{4})`)

// lastSetupCode is the newest setup code in the log, as typed by a person.
func (l *logBuffer) lastSetupCode(t *testing.T) string {
	t.Helper()
	lines := l.all()
	for i := len(lines) - 1; i >= 0; i-- {
		if m := setupCodeLine.FindStringSubmatch(lines[i]); m != nil {
			return m[1] + "-" + m[2]
		}
	}
	t.Fatalf("no setup code in the log:\n%s", l)
	return ""
}

// problemsTo is a server's problem lines, written with logf.
func problemsTo(logf func(string, ...any)) func(kind string, kv ...any) {
	return func(kind string, kv ...any) { logf("%s", problemLine(kind, kv...)) }
}
