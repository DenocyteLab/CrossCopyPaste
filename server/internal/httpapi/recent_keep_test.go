package httpapi

import (
	"strconv"
	"testing"
	"time"
)

// A key at its limit isn't forgotten when a flood of other keys comes.
func TestLimiterKeepsAKeyAtItsLimit(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(func() time.Time { return now })
	for range 3 {
		l.Allow("victim", 3, time.Hour)
	}
	if l.Allow("victim", 3, time.Hour) {
		t.Fatal("a fourth in the hour")
	}
	for i := range 2 * maxLimiterKeys {
		l.Allow("flood-"+strconv.Itoa(i), 3, time.Hour)
		l.Allow("flood-"+strconv.Itoa(i), 3, time.Hour)
	}
	if l.Allow("victim", 3, time.Hour) {
		t.Fatal("the flood made it forget")
	}
	now = now.Add(time.Hour)
	if !l.Allow("victim", 3, time.Hour) {
		t.Fatal("still refused once the hour is over")
	}
}
