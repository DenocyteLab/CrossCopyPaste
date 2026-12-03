package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// config is ~/.config/ccopy/config (or $CCOPY_CONFIG): KEY=value lines, mode 600.
type config struct {
	URL   string // CCOPY_URL
	Token string // CCOPY_TOKEN: this device's own token
	Key   string // CCOPY_KEY: the content key, base64url
	CA    string // CCOPY_CA: the server's own CA, for using it directly on your network
}

// unraidConfig survives Unraid's reboots (it's on the flash drive).
const unraidConfig = "/boot/config/ccopy/config"

func configPath() string {
	if p := os.Getenv("CCOPY_CONFIG"); p != "" {
		return p
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	p := filepath.Join(dir, "ccopy", "config")
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(unraidConfig); err == nil {
			return unraidConfig
		}
	}
	return p
}

func loadConfig(path string) (config, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return config{}, errors.New("not set up yet. Sign in to Cross Copy Paste Cloud: ccopy login (or, for your own server: ccopy setup)")
	}
	if err != nil {
		return config{}, err
	}
	defer f.Close()
	var c config
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch strings.TrimSpace(k) {
		case "CCOPY_URL":
			c.URL = v
		case "CCOPY_TOKEN":
			c.Token = v
		case "CCOPY_KEY":
			c.Key = v
		case "CCOPY_CA":
			c.CA = v
		}
	}
	if err := sc.Err(); err != nil {
		return config{}, err
	}
	switch {
	case c.Token != "" && c.Key == "":
		return config{}, errors.New("this config is from the old ccopy, before end-to-end encryption. Set this machine up again: ccopy setup")
	case c.URL == "" || c.Token == "" || c.Key == "":
		return config{}, fmt.Errorf("%s is incomplete. Set this machine up again: ccopy setup", path)
	}
	if c.CA != "" && !filepath.IsAbs(c.CA) {
		c.CA = filepath.Join(filepath.Dir(path), c.CA)
	}
	return c, nil
}

// save writes the config readable only by you, replacing it in one step.
func (c config) save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body := "# Cross Copy Paste: ccopy's settings, written by `ccopy login` or `ccopy setup`.\n" +
		"# CCOPY_TOKEN and CCOPY_KEY are secrets: this device's token, and the key to your clips.\n" +
		"CCOPY_URL=" + c.URL + "\nCCOPY_TOKEN=" + c.Token + "\nCCOPY_KEY=" + c.Key + "\n"
	if c.CA != "" {
		body += "CCOPY_CA=" + c.CA + "\n"
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (c config) client() (*client, error) {
	key, err := unb64(c.Key)
	if err != nil || len(key) != keyBytes {
		return nil, errors.New("CCOPY_KEY in the config isn't a key. Set this machine up again: ccopy setup")
	}
	var ca []byte
	if c.CA != "" {
		if ca, err = os.ReadFile(c.CA); err != nil {
			return nil, fmt.Errorf("can't read the server's certificate: %v", err)
		}
	}
	cl, err := newClient(c.URL, c.Token, key, ca)
	if err == nil {
		cl.cloud = strings.TrimRight(c.URL, "/") == cloudURL()
	}
	return cl, err
}
