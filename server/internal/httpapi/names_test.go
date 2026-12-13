package httpapi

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
		strings.Repeat("x", MaxNameLen): strings.Repeat("x", MaxNameLen),
		// Longer: cut, without a space at the end.
		strings.Repeat("x", MaxNameLen+5):           strings.Repeat("x", MaxNameLen),
		"build-runner-eu-central-1-production-04":   "build-runner-eu-central-",
		"Ana’s MacBook Pro 16-inch (2023) Work":     "Ana’s MacBook Pro 16-inc",
		strings.Repeat("x", MaxNameLen-1) + " tail": strings.Repeat("x", MaxNameLen-1),
		strings.Repeat("é", MaxNameLen) + "🍳":       strings.Repeat("é", MaxNameLen),
	} {
		if got, err := CleanName(in); err != nil || got != want {
			t.Errorf("CleanName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "   ", "\x00\x01"} {
		if _, err := CleanName(in); err == nil {
			t.Errorf("CleanName(%q) should fail", in)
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
		if got := CleanApp(in); got != want {
			t.Errorf("CleanApp(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanHost(t *testing.T) {
	for in, want := range map[string]string{
		"Clips.Example.com":               "clips.example.com",
		"192.168.1.10:8443":               "192.168.1.10:8443",
		"[::1]:8443":                      "[::1]:8443",
		"":                                "",
		"a b":                             "",
		"x<script>":                       "",
		strings.Repeat("a", MaxHostLen+1): "",
	} {
		if got := CleanHost(in); got != want {
			t.Errorf("CleanHost(%q) = %q, want %q", in, got, want)
		}
	}
}
