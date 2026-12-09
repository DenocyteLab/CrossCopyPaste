package relay

import (
	"context"
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/auth"
	"crosscopypaste/server/internal/clips"
)

func TestProblemLine(t *testing.T) {
	got := problemLine("server-error", "path", "/api/login", "status", 500, "error", `said "no" twice`, "empty", "")
	want := `problem server-error path=/api/login status=500 error="said \"no\" twice" empty=""`
	if got != want {
		t.Fatalf("%s\nwant %s", got, want)
	}
}

// Past the free tries, wrong passwords for a real account slow it down, and
// the log says so; an address without an account isn't logged.
func TestSignInSlowedIsLogged(t *testing.T) {
	clk := newClock()
	logs := &logBuffer{}
	a := auth.New(clk.now, logs.logf, problemsTo(logs.logf))
	pub, _, _ := ed25519.GenerateKey(nil)
	for i := 0; i < auth.FreeTries+1; i++ {
		ch := a.Challenge("acct-1")
		if err := a.VerifySignature(auth.ProofLogin, "acct-1", "203.0.113.7", pub, ch, make([]byte, ed25519.SignatureSize)); err == nil {
			t.Fatal("a wrong signature passed")
		}
		ch = a.Challenge("none-x")
		a.VerifySignature(auth.ProofLogin, "none-x", "203.0.113.8", nil, ch, make([]byte, ed25519.SignatureSize))
		clk.advance(time.Hour)
	}
	out := logs.String()
	if !strings.Contains(out, "problem sign-in-slowed account=acct-1 wait=") || strings.Contains(out, "none-x") || strings.Contains(out, "203.0.113") {
		t.Fatalf("%s", out)
	}
}

// The stats line comes when something changed.
func TestStatsLine(t *testing.T) {
	s, logs := newTestServer(t)
	s.logStats()
	s.logStats()
	if err := s.clips.Put("a", clips.Clip{IV: make([]byte, IVSize), Data: make([]byte, 100)}); err != nil {
		t.Fatal(err)
	}
	s.logStats()
	var stats []string
	for _, l := range logs.all() {
		if strings.HasPrefix(l, "stats ") {
			stats = append(stats, l)
		}
	}
	if len(stats) != 2 || stats[0] != "stats clips=0 bytes=0 budget=0 sent=0" || !strings.HasPrefix(stats[1], "stats clips=1 bytes=") || !strings.HasSuffix(stats[1], " sent=1") {
		t.Fatalf("%q", stats)
	}
}

// Stopping logs the stats line once more, so the clips sent since the last
// minute's line are counted too.
func TestStatsLineWhenStopping(t *testing.T) {
	s, logs := newTestServer(t)
	s.logStats()
	if err := s.clips.Put("a", clips.Clip{IV: make([]byte, IVSize), Data: make([]byte, 100)}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Run(ctx)
	var last string
	for _, l := range logs.all() {
		if strings.HasPrefix(l, "stats ") {
			last = l
		}
	}
	if !strings.HasSuffix(last, " sent=1") {
		t.Fatalf("the last stats line: %q", last)
	}
}
