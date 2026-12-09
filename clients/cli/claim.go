package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
)

// claimKey is 32 random bytes this machine keeps next to its config
// (claim-key), made the first time: what it claims setup codes with
// (docs/protocol.md, Devices). If it can't be kept, a new one each time,
// which only means claiming again after a lost answer needs a new code.
func claimKey(config string) []byte {
	key := make([]byte, 32)
	if config == "" {
		rand.Read(key)
		return key
	}
	path := filepath.Join(filepath.Dir(config), "claim-key")
	if b, err := os.ReadFile(path); err == nil {
		if key, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(b))); err == nil && len(key) == 32 {
			return key
		}
	}
	rand.Read(key)
	if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
		os.WriteFile(path, []byte(base64.RawURLEncoding.EncodeToString(key)+"\n"), 0o600)
	}
	return key
}

// claimValue is HMAC-SHA256 of the setup token, keyed with claimKey.
func claimValue(key []byte, setupToken string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(setupToken))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
