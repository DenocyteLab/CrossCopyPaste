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

// A release image says its version as its tag (v0.6.1), and lists only the
// apps its release has; a build without a release version says nothing.
func TestNewestApps(t *testing.T) {
	all := newestApps("v0.6.1", "")
	if len(all) != len(UpdatedApps) || all["macos"] != "0.6.1" || all["cli"] != "0.6.1" {
		t.Fatalf("all: %v", all)
	}
	if got := newestApps("0.6.1", ""); len(got) != len(UpdatedApps) || got["android"] != "0.6.1" {
		t.Fatalf("without the v: %v", got)
	}
	some := newestApps("v0.6.1", "windows, macos,ios")
	if len(some) != 2 || some["windows"] != "0.6.1" || some["macos"] != "0.6.1" {
		t.Fatalf("some: %v", some)
	}
	for _, v := range []string{"", "dev", "test", "edge-931e526", "v0.6", "0.6.1.2", "vv0.6.1", "0.6.x"} {
		if got := newestApps(v, ""); got != nil {
			t.Errorf("%q: %v", v, got)
		}
	}
}
