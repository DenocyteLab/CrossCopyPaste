package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReleaseNames(t *testing.T) {
	for _, c := range []struct{ goos, goarch, want string }{
		{"linux", "amd64", "ccopy-linux-amd64"},
		{"linux", "arm64", "ccopy-linux-arm64"},
		{"darwin", "arm64", "ccopy-macos-arm64"},
		{"darwin", "amd64", "ccopy-macos-amd64"},
	} {
		if got, err := assetName(c.goos, c.goarch); err != nil || got != c.want {
			t.Errorf("%s/%s: %q, %v", c.goos, c.goarch, got, err)
		}
	}
	if _, err := assetName("windows", "amd64"); err == nil {
		t.Error("windows has the tray app, not ccopy")
	}
}

func TestNewerVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.2", true},
		{"0.1.10", "0.1.9", true},
		{"1.0.0", "0.9.9", true},
		{"0.1.2", "0.1.2", false},
		{"0.1.2", "0.2.0", false},
		{"0.2.0", "dev", true},
		{"latest", "0.1.2", false},
	} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

var testReleaseKey = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))

// A fake releases page: "latest" redirects to tag, which has the binary
// for this system and a SHA256SUMS.txt (with sum, or the binary's own).
// It's signed with testReleaseKey, for signedTag.
func fakeReleases(t *testing.T, tag string, bin []byte, sum string, signedTag ...string) string {
	t.Helper()
	asset, err := assetName(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	if sum == "" {
		s := sha256.Sum256(bin)
		sum = hex.EncodeToString(s[:])
	}
	sums := []byte("0000000000000000000000000000000000000000000000000000000000000000  crosscopypaste.exe\n" + sum + "  " + asset + "\n")
	mux := http.NewServeMux()
	mux.HandleFunc("HEAD /releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/"+tag, http.StatusFound)
	})
	mux.HandleFunc("GET /releases/download/"+tag+"/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Write(sums)
	})
	mux.HandleFunc("GET /releases/download/"+tag+"/SHA256SUMS.txt.sig", func(w http.ResponseWriter, r *http.Request) {
		forTag := tag
		if len(signedTag) > 0 {
			forTag = signedTag[0]
		}
		sig := ed25519.Sign(testReleaseKey, append([]byte("Cross Copy Paste release "+forTag+"\n"), sums...))
		w.Write([]byte(base64.StdEncoding.EncodeToString(sig) + "\n"))
	})
	mux.HandleFunc("GET /releases/download/"+tag+"/"+asset, func(w http.ResponseWriter, r *http.Request) {
		w.Write(bin)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/releases"
}

func TestUpdate(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("ccopy is for Linux and macOS")
	}
	newBin := []byte("#!/bin/sh\necho 'ccopy 9.9.9'\n") // stands in for the new ccopy
	dir := t.TempDir()
	self, flash := filepath.Join(dir, "ccopy"), filepath.Join(dir, "flash", "ccopy")
	setUp := func() {
		os.WriteFile(self, []byte("old"), 0o755)
		os.MkdirAll(filepath.Dir(flash), 0o755)
		os.WriteFile(flash, []byte("old"), 0o644)
	}
	var out, errOut bytes.Buffer
	key := []byte(testReleaseKey.Public().(ed25519.PublicKey))
	run := func(releases string) int {
		out.Reset()
		errOut.Reset()
		a := &app{stdout: &out, stderr: &errOut, now: time.Now, releases: releases, self: self, flashCopy: flash, releaseKey: key}
		return a.run([]string{"update"})
	}

	setUp()
	if code := run(fakeReleases(t, "v9.9.9", newBin, "")); code != 0 {
		t.Fatalf("update: exit %d: %s", code, errOut.String())
	}
	if got, _ := os.ReadFile(self); !bytes.Equal(got, newBin) {
		t.Errorf("ccopy wasn't replaced: %q", got)
	}
	if got, _ := os.ReadFile(flash); !bytes.Equal(got, newBin) {
		t.Errorf("the flash drive's copy wasn't replaced: %q", got)
	}
	if st, _ := os.Stat(self); st.Mode().Perm() != 0o755 {
		t.Errorf("its mode is now %v", st.Mode())
	}
	if !strings.Contains(out.String(), "Updated ccopy "+version+" → 9.9.9.") || !strings.Contains(out.String(), "stays after a reboot") {
		t.Errorf("update said %q", out.String())
	}

	// A download that doesn't match the checksum changes nothing.
	setUp()
	if code := run(fakeReleases(t, "v9.9.9", newBin, strings.Repeat("ab", 32))); code != 1 || !strings.Contains(errOut.String(), "doesn't match") {
		t.Errorf("bad checksum: exit %d: %s", code, errOut.String())
	}
	if got, _ := os.ReadFile(self); string(got) != "old" {
		t.Errorf("ccopy changed after a bad download: %q", got)
	}

	// Nor does one that isn't signed by us, or signed as another version.
	for name, do := range map[string]func() int{
		"another key": func() int { key = make([]byte, 32); return run(fakeReleases(t, "v9.9.9", newBin, "")) },
		"an older release passed off as a newer": func() int {
			key = testReleaseKey.Public().(ed25519.PublicKey)
			return run(fakeReleases(t, "v9.9.9", newBin, "", "v0.0.1"))
		},
		"our own key, not the test's": func() int { key = nil; return run(fakeReleases(t, "v9.9.9", newBin, "")) },
	} {
		setUp()
		if code := do(); code != 1 || !strings.Contains(errOut.String(), "isn't signed by Cross Copy Paste") {
			t.Errorf("%s: exit %d: %s", name, code, errOut.String())
		}
		if got, _ := os.ReadFile(self); string(got) != "old" {
			t.Errorf("%s: ccopy changed: %q", name, got)
		}
	}
	key = testReleaseKey.Public().(ed25519.PublicKey)

	// A binary that doesn't run (or says another version) changes nothing.
	setUp()
	if code := run(fakeReleases(t, "v9.9.9", []byte("#!/bin/sh\necho 'ccopy 1.0.0'\n"), "")); code != 1 || !strings.Contains(errOut.String(), "didn't run here") {
		t.Errorf("wrong binary: exit %d: %s", code, errOut.String())
	}
	if got, _ := os.ReadFile(self); string(got) != "old" {
		t.Errorf("ccopy changed after a wrong binary: %q", got)
	}

	// Already the latest.
	setUp()
	if code := run(fakeReleases(t, "v"+version, newBin, "")); code != 0 || out.String() != "ccopy "+version+" is the latest version.\n" {
		t.Errorf("up to date: exit %d: %q %s", code, out.String(), errOut.String())
	}
}
