package httpapi

// Tidying what devices and browsers send before it's stored: device names,
// app labels and addresses.

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxNameLen = 24 // fits every app's one-line rows; a longer name is cut
	maxAppLen  = 32
	MaxHostLen = 260 // a DNS name, a port and brackets
)

// NameError says what is wrong with a name.
type NameError string

func (e NameError) Error() string { return string(e) }

// CleanName tidies a device name: no control characters, no runs of spaces,
// 1 to MaxNameLen characters. A longer one is cut, not refused, so a
// computer with a long name (which the apps send as it is) still signs in.
func CleanName(s string) (string, error) {
	var b strings.Builder
	space := false
	for _, r := range strings.ToValidUTF8(s, "") {
		switch {
		case unicode.IsSpace(r):
			space = b.Len() > 0
			continue
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	name := b.String()
	if utf8.RuneCountInString(name) > MaxNameLen {
		name = strings.TrimRight(string([]rune(name)[:MaxNameLen]), " ")
	}
	if name == "" {
		return "", NameError("give the device a name")
	}
	return name, nil
}

// CleanApp keeps an app label like "android/0.2.0" short and plain.
func CleanApp(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) > maxAppLen {
		s = s[:maxAppLen]
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("./-_+", r)) {
			return ""
		}
	}
	return s
}

// CleanHost tidies a request's Host header ("name", "name:port", "[v6]:port")
// for the device list, or returns "" if it isn't one.
func CleanHost(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > MaxHostLen {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune(".-:[]", r)) {
			return ""
		}
	}
	return s
}

// RandomBase64URL is n random bytes as unpadded base64url.
func RandomBase64URL(n int) string {
	return base64.RawURLEncoding.EncodeToString(RandomBytes(n))
}

// RandomBytes is n random bytes.
func RandomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return b
}
