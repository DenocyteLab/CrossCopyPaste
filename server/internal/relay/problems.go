package relay

// Problem lines: one log line for each thing that went wrong, for whoever
// runs the server. They look like
//
//	problem clip-too-big account=7f3c… device=a1b2c3d4e5f60718 bytes=23456 limit=16384
//
// They name accounts and devices by ID only: never an email address, a
// device's name, an IP address, or anything in a clip (docs/server.md lists
// every kind). A stats line every minute says how full the server is.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// problemLine makes a problem line from its kind and key-value pairs.
func problemLine(kind string, kv ...any) string {
	var b strings.Builder
	b.WriteString("problem ")
	b.WriteString(kind)
	for i := 0; i+1 < len(kv); i += 2 {
		v := fmt.Sprint(kv[i+1])
		if v == "" || strings.ContainsFunc(v, func(r rune) bool { return r == '"' || r == '=' || !unicode.IsGraphic(r) || unicode.IsSpace(r) }) {
			v = strconv.Quote(v)
		}
		fmt.Fprintf(&b, " %s=%s", kv[i], v)
	}
	return b.String()
}

// problem logs a problem line.
func (s *Server) problem(kind string, kv ...any) {
	s.logf("%s", problemLine(kind, kv...))
}

// logStats logs how many clips are waiting, how much memory they take, and
// how many were sent since the server started, if that changed since it last
// did.
func (s *Server) logStats() {
	clips, used, budget, sent := s.store.Stats()
	line := fmt.Sprintf("stats clips=%d bytes=%d budget=%d sent=%d", clips, used, budget, sent)
	if line != s.lastStats {
		s.lastStats = line
		s.logf("%s", line)
	}
}
