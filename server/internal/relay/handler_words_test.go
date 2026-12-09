package relay

import "testing"

// The same words every app uses for a clip size.
func TestClipWords(t *testing.T) {
	for bytes, want := range map[int64]string{
		16 << 10: "about 2,500 words",
		1 << 20:  "about 150,000 words",
		16 << 20: "about 2,500,000 words",
		600:      "about 100 words",
		3:        "about 0 words",
	} {
		if got := ClipWords(bytes); got != want {
			t.Errorf("%d: %q, want %q", bytes, got, want)
		}
	}
}
