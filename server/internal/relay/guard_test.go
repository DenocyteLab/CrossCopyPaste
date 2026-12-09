package relay

import (
	"testing"
)

// Wrong passwords make the next try wait, longer each time, for that account
// and client only.
// An account guessed at from everywhere: its owner's own devices carry on.
func TestLogPath(t *testing.T) {
	for p, want := range map[string]string{
		"/api/devices":                 "/api/devices",
		"/café":                        "/café",
		"/x\n2026/12/04 Setup code: 1": `"/x\n2026/12/04 Setup code: 1"`,
		"/\x1b[31m":                    `"/\x1b[31m"`,
		"/\u202e":                      `"/\u202e"`,
	} {
		if got := logPath(p); got != want {
			t.Errorf("%q: %s, want %s", p, got, want)
		}
	}
}
