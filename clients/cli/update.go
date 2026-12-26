package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// releases is where `ccopy update` looks for new versions: the project's
// GitHub releases, which the download links in docs/linux.md point at too.
const releases = "https://github.com/DenocyteLab/CrossCopyPaste/releases"

// flashCopy is where Unraid keeps ccopy (/boot/config/go installs it from
// there at boot), so an update has to reach it to outlast a reboot.
const flashCopy = "/boot/config/ccopy/ccopy"

// maxBinary is the most `ccopy update` downloads: ccopy is about 7 MB.
const maxBinary = 64 << 20

// releaseKey is what releases are signed with. Its private half is kept outside
// GitHub (scripts/publish-release.sh), so nobody can pass off another ccopy by
// getting into the project's GitHub.
const releaseKey = "/SOaQDVUDh3VcKMhmATF6w+JFToIblsy0Mca8txfMuk="

// spareReleaseKey is a second key, made and kept offline apart from the first.
// If that one is lost or leaked, releases are signed with this one, which
// every ccopy since it was added already trusts: no copy is left without
// updates.
const spareReleaseKey = "AiZKsSnNsrkdINer2PndokDZVP//n1b3+o/qQ5IBqMU="

// releaseKeys are the keys a release may be signed with.
var releaseKeys = []string{releaseKey, spareReleaseKey}

// update replaces this ccopy with the latest release's, after checking it
// against the release's signed SHA256SUMS.txt and running it once.
func (a *app) update(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("update takes no arguments")
	}
	asset, err := assetName(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	base := a.releases
	if base == "" {
		base = releases
	}

	tag, fromServer := a.serversVersion()
	if !fromServer {
		var err error
		if tag, err = latestTag(ctx, base); err != nil {
			return err
		}
	}
	latest := strings.TrimPrefix(tag, "v")
	if !newer(latest, version) {
		if fromServer {
			fmt.Fprintf(a.stdout, "ccopy %s is up to date.\n", version)
		} else {
			fmt.Fprintf(a.stdout, "ccopy %s is the latest version.\n", version)
		}
		return nil
	}

	sums, err := a.download(ctx, base+"/download/"+tag+"/SHA256SUMS.txt", 1<<20)
	if err != nil {
		return fmt.Errorf("couldn't get the release's checksums: %w", err)
	}
	sig, err := a.download(ctx, base+"/download/"+tag+"/SHA256SUMS.txt.sig", 1<<10)
	if err != nil {
		return fmt.Errorf("couldn't get the release's signature: %w", err)
	}
	keys := a.releaseKeys
	if keys == nil {
		for _, k := range releaseKeys {
			key, _ := base64.StdEncoding.DecodeString(k)
			keys = append(keys, key)
		}
	}
	if !signed(keys, tag, sums, sig) {
		return fmt.Errorf("release %s isn't signed by Cross Copy Paste; nothing was changed", tag)
	}
	want, ok := checksum(sums, asset)
	if !ok {
		return fmt.Errorf("release %s has no %s", tag, asset)
	}
	bin, err := a.download(ctx, base+"/download/"+tag+"/"+asset, maxBinary)
	if err != nil {
		return fmt.Errorf("couldn't download %s: %w", asset, err)
	}
	if got := sha256.Sum256(bin); hex.EncodeToString(got[:]) != want {
		return fmt.Errorf("the download of %s doesn't match the release's checksum; nothing was changed", asset)
	}

	self := a.self
	if self == "" {
		if self, err = os.Executable(); err != nil {
			return err
		}
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	if err := replace(ctx, self, bin, latest); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("can't replace %s (permission denied). Run: sudo ccopy update", self)
		}
		return err
	}
	fmt.Fprintf(a.stdout, "Updated ccopy %s → %s.\n", version, latest)
	if c, err := a.client(); err == nil {
		c.checkIn(latest)
	}

	flash := a.flashCopy
	if flash == "" {
		flash = flashCopy
	}
	if flash != self {
		if _, err := os.Stat(flash); err == nil {
			if err := writeFileAtomic(flash, bin, 0o755); err != nil {
				return fmt.Errorf("updated %s, but not %s, which Unraid installs at boot: %w", self, flash, err)
			}
			fmt.Fprintf(a.stdout, "Also updated %s, so it stays after a reboot.\n", flash)
		}
	}
	return nil
}

// assetName is the release file for this system, as clients/cli/Dockerfile names them.
func assetName(goos, goarch string) (string, error) {
	osName := map[string]string{"linux": "linux", "darwin": "macos"}[goos]
	if osName == "" || (goarch != "amd64" && goarch != "arm64") {
		return "", fmt.Errorf("there's no ccopy release for %s/%s; build it from source (clients/cli)", goos, goarch)
	}
	return "ccopy-" + osName + "-" + goarch, nil
}

// serversVersion is the release to update to when the server this ccopy is set
// up with names one (GET /api/status's "apps", as the update hint says), like
// "v0.5.9": the release that server goes with, which has ccopy, while GitHub's
// latest may be one without it. False when it names none, or ccopy isn't set
// up, or the server doesn't answer: then GitHub's latest.
func (a *app) serversVersion() (string, bool) {
	c, err := a.client()
	if err != nil {
		return "", false
	}
	v := c.newestApps()["cli"]
	if _, ok := parseVersion(v); !ok {
		return "", false
	}
	return "v" + v, true
}

// latestTag reads where GitHub's "latest release" page redirects: …/tag/v0.2.0.
func latestTag(ctx context.Context, base string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, base+"/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "ccopy/"+version)
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("couldn't check for updates: %w", err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode/100 != 3 || !strings.Contains(loc, "/tag/") {
		return "", fmt.Errorf("couldn't check for updates: GitHub answered %s", printable(resp.Status))
	}
	tag := path.Base(loc)
	if !strings.HasPrefix(tag, "v") {
		return "", fmt.Errorf("couldn't check for updates: unexpected release %q", tag)
	}
	return tag, nil
}

func (a *app) download(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ccopy/"+version)
	// Release files come from GitHub, however it redirects.
	c := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		h := r.URL.Hostname()
		if len(via) > 5 || a.releases == "" && (r.URL.Scheme != "https" || h != "github.com" && !strings.HasSuffix(h, ".githubusercontent.com")) {
			return errors.New("it was sent somewhere else")
		}
		return nil
	}}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(printable(resp.Status))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("too large")
	}
	return data, nil
}

// signed is whether sig is the release's signature by one of keys, for its tag
// and its SHA256SUMS.txt together (so that an older release's isn't good for a
// newer tag).
func signed(keys [][]byte, tag string, sums, sig []byte) bool {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil {
		return false
	}
	msg := append([]byte("Cross Copy Paste release "+tag+"\n"), sums...)
	for _, key := range keys {
		if len(key) == ed25519.PublicKeySize && ed25519.Verify(key, msg, raw) {
			return true
		}
	}
	return false
}

// checksum finds a file's SHA-256 in `sha256sum` output.
func checksum(sums []byte, name string) (string, bool) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name && len(fields[0]) == 64 {
			return strings.ToLower(fields[0]), true
		}
	}
	return "", false
}

// newer reports whether version a (like "0.2.0") is later than b. A b that
// isn't a release number (a development build) is older than any release.
func newer(a, b string) bool {
	pa, oka := parseVersion(a)
	pb, okb := parseVersion(b)
	if !oka {
		return false
	}
	if !okb {
		return true
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parseVersion(s string) ([3]int, bool) {
	var v [3]int
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		// Digits only: Atoi would also take "+9".
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return v, false
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// replace puts the new binary in place of self in one step (a new file in the
// same folder, renamed over it), after running it once to make sure it works
// here and is the version it should be.
func replace(ctx context.Context, self string, bin []byte, want string) error {
	mode := os.FileMode(0o755)
	if st, err := os.Stat(self); err == nil {
		mode = st.Mode().Perm() | 0o100
	}
	dir := filepath.Dir(self)
	tmp, err := os.CreateTemp(dir, ".ccopy-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, tmp.Name(), "version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "ccopy "+want {
		return fmt.Errorf("the new ccopy didn't run here (%q, %v); nothing was changed", strings.TrimSpace(string(out)), err)
	}
	return os.Rename(tmp.Name(), self)
}

// writeFileAtomic writes a file through a temporary one in the same folder.
// The mode is best effort: Unraid's flash drive (FAT) keeps its own.
func writeFileAtomic(name string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), ".ccopy-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	_ = tmp.Chmod(mode)
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}
