package owner_test

import (
	"strings"
	"testing"
)

// A line of the log can't be made up by asking for it.
func TestLogCantBeForged(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.Request(e.Plain, "GET", "/api/x%0A2026/12/04%2000:00:00%20Setup%20code:%201111-2222", nil)
	for _, line := range e.Logs.All() {
		if strings.Contains(line, "\n") {
			t.Errorf("logged %q", line)
		}
	}
}
