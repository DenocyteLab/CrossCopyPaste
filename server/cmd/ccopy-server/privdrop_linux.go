//go:build linux

package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"crosscopypaste/server/internal/store"
)

// dropPrivileges lets the container start as root, so that a freshly created
// (root-owned) bind mount just works, then hands the data directory to
// PUID:PGID (default 99:100, Unraid's nobody:users) and switches to that user
// before anything else happens. If the container was started with --user, it
// does nothing.
func dropPrivileges(dataDir string, getenv func(string) string) error {
	if os.Getuid() != 0 {
		return nil
	}
	uid, err := idFromEnv(getenv, "PUID", 99)
	if err != nil {
		return err
	}
	gid, err := idFromEnv(getenv, "PGID", 100)
	if err != nil {
		return err
	}
	if uid == 0 {
		log.Printf("warning: PUID=0, running as root")
		return nil
	}

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("cannot create data directory %s: %w", dataDir, err)
	}
	fi, err := os.Stat(dataDir)
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != uid || int(st.Gid) != gid {
		if err := os.Chown(dataDir, uid, gid); err != nil {
			return fmt.Errorf("cannot give %s to PUID %d / PGID %d: %w (fix its ownership on the host, or run the container as that user)", dataDir, uid, gid, err)
		}
	}
	// Best effort: files left behind by an earlier run under a different user.
	for _, f := range append([]string{caCertFile, caKeyFile, srvCertFile, srvKeyFile}, store.Files...) {
		_ = os.Lchown(filepath.Join(dataDir, f), uid, gid)
	}

	return switchUser(uid, gid)
}

func switchUser(uid, gid int) error {
	if err := syscall.Setgroups(nil); err != nil {
		return fmt.Errorf("dropping supplementary groups: %w", err)
	}
	if err := syscall.Setgid(gid); err != nil {
		return fmt.Errorf("switching to PGID %d: %w", gid, err)
	}
	if err := syscall.Setuid(uid); err != nil {
		return fmt.Errorf("switching to PUID %d: %w", uid, err)
	}
	return nil
}

// becomeOwner is dropPrivileges without touching the data folder: for the
// health check, which Docker starts as root. In a container with no
// DAC_OVERRIDE, root can't enter the data folder (mode 700) that PUID owns.
func becomeOwner(getenv func(string) string) error {
	if os.Getuid() != 0 {
		return nil
	}
	uid, err := idFromEnv(getenv, "PUID", 99)
	if err != nil {
		return err
	}
	gid, err := idFromEnv(getenv, "PGID", 100)
	if err != nil {
		return err
	}
	if uid == 0 {
		return nil
	}
	return switchUser(uid, gid)
}

func idFromEnv(getenv func(string) string, key string, def int) (int, error) {
	v := strings.TrimSpace(getenv(key))
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 1<<31-1 {
		return 0, fmt.Errorf("%s=%q must be a numeric user/group id", key, v)
	}
	return n, nil
}
