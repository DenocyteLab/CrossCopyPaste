package relay

import "testing"

func TestParseMinApps(t *testing.T) {
	got, err := ParseMinApps(" android=0.4.0, windows = 0.4.1 ,cli=1 ")
	if err != nil || len(got) != 3 || got["android"] != "0.4.0" || got["windows"] != "0.4.1" || got["cli"] != "1" {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := ParseMinApps(""); err != nil || len(got) != 0 {
		t.Fatalf("none: %v %v", got, err)
	}
	for _, bad := range []string{"android", "android=", "android=0.4.x", "toaster=1.0", "android=0..4"} {
		if _, err := ParseMinApps(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
}

func TestOlderThan(t *testing.T) {
	for _, c := range []struct {
		v, min string
		older  bool
	}{
		{"0.3.9", "0.4.0", true}, {"0.4.0", "0.4.0", false}, {"0.4.1", "0.4.0", false},
		{"0.10.0", "0.9.0", false}, {"0.4", "0.4.0", false}, {"0.4", "0.4.1", true}, {"1.0.0", "0.9.9", false},
	} {
		if got := olderThan(c.v, c.min); got != c.older {
			t.Errorf("olderThan(%q, %q) = %v", c.v, c.min, got)
		}
	}
}
