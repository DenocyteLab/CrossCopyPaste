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
		"/x account=1 count=9":         `"/x account=1 count=9"`,
	} {
		if got := logPath(p); got != want {
			t.Errorf("%q: %s, want %s", p, got, want)
		}
	}
}

// A request line starts with HTTP's own method, or OTHER: never a word that
// makes it read as another kind of line ("problem …").
func TestLogMethod(t *testing.T) {
	for m, want := range map[string]string{"GET": "GET", "DELETE": "DELETE", "OPTIONS": "OPTIONS", "problem": "OTHER", "get": "OTHER", "": "OTHER"} {
		if got := logMethod(m); got != want {
			t.Errorf("%q: %s, want %s", m, got, want)
		}
	}
}
