package relay

// Tidying what devices and browsers send before it's stored: device names,
// app labels and addresses.

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxNameLen = 40
	maxAppLen  = 32
	maxHostLen = 260 // a DNS name, a port and brackets
)

type nameError string

func (e nameError) Error() string { return string(e) }

// cleanName tidies a device name: no control characters, no runs of spaces,
// 1 to maxNameLen characters.
func cleanName(s string) (string, error) {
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
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return "", nameError("give the device a name")
	case n > maxNameLen:
		return "", nameError(fmt.Sprintf("the name is too long (max %d characters)", maxNameLen))
	}
	return name, nil
}

// cleanApp keeps an app label like "android/0.2.0" short and plain.
func cleanApp(s string) string {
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

// cleanHost tidies a request's Host header ("name", "name:port", "[v6]:port")
// for the device list, or returns "" if it isn't one.
func cleanHost(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > maxHostLen {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune(".-:[]", r)) {
			return ""
		}
	}
	return s
}

func randomBase64URL(n int) string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(n))
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return b
}
