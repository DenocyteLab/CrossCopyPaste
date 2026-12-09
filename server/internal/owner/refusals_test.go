package owner_test

import (
	"strings"
	"testing"

	"crosscopypaste/server/internal/relaytest"
)

// A flood of refused requests writes one line a minute for each address, not
// one each, so it can't fill the disk.
func TestRefusalsLoggedOnceAMinute(t *testing.T) {
	e := newEnv(t, 1<<20, nil)
	e.setUp()
	before := len(e.Logs.All())
	for range 500 {
		e.Device("not-a-token", "POST", "/device/claim", relaytest.Claim("x"))
	}
	lines := e.Logs.All()[before:]
	if len(lines) > 3 {
		t.Fatalf("%d lines for 500 refusals:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	e.Clock.Advance(61e9)
	e.Device("not-a-token", "POST", "/device/claim", relaytest.Claim("x"))
	if last := e.Logs.All(); !strings.Contains(last[len(last)-1], "and 499 more like it") {
		t.Fatalf("the next minute's line: %s", last[len(last)-1])
	}
}
