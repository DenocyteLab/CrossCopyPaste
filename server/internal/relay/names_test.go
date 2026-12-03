package relay

import (
	"strings"
	"testing"
)

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"Ana’s iPhone":                  "Ana’s iPhone",
		"  a\tb\n c  ":                  "a b c",
		"zero​width":                    "zerowidth",
		"bell\x07":                      "bell",
		"Küche 🍳":                       "Küche 🍳",
		strings.Repeat("x", maxNameLen): strings.Repeat("x", maxNameLen),
	} {
		if got, err := cleanName(in); err != nil || got != want {
			t.Errorf("cleanName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "   ", "\x00\x01", strings.Repeat("x", maxNameLen+1)} {
		if _, err := cleanName(in); err == nil {
			t.Errorf("cleanName(%q) should fail", in)
		}
	}
}

func TestCleanApp(t *testing.T) {
	for in, want := range map[string]string{
		"Android/0.2.0":         "android/0.2.0",
		"windows/1.0":           "windows/1.0",
		"evil<script>":          "",
		strings.Repeat("a", 50): strings.Repeat("a", maxAppLen),
		"":                      "",
	} {
		if got := cleanApp(in); got != want {
			t.Errorf("cleanApp(%q) = %q, want %q", in, got, want)
		}
	}
}
