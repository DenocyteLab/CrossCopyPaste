package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Clips are AES-256-GCM with the content key, a fresh 12-byte IV each, and
// "ccopy v2 clip" as additional data. Inside are a line of JSON saying who sent
// it and when, and the text (docs/protocol.md).
var clipAAD = []byte("ccopy v2 clip")

const (
	keyBytes = 32
	// maxHeader is how much that line may take, with the line break after it.
	maxHeader = 256
)

var errDecrypt = errors.New("the clip couldn't be decrypted: it was sent with a different secret. If you changed the secret, set the device that sent it up again")

// errDecryptCloud is errDecrypt on the Cloud, where accounts have a password,
// not a secret. It's still errDecrypt to errors.Is.
var errDecryptCloud error = cloudDecrypt{}

type cloudDecrypt struct{}

func (cloudDecrypt) Error() string {
	return "the clip couldn't be decrypted: it was sent with a different key. If your password was reset, sign in again on the device that sent it"
}

func (cloudDecrypt) Unwrap() error { return errDecrypt }

// errStale: a clip from longer ago (or later) than one can wait, which the
// server may have kept.
var errStale = errors.New("the clip is too old, so it wasn't opened. If you just sent it, check the date and time on both devices")

// clipHeader is what a clip says about itself, encrypted with it, so that the
// server can't change it.
type clipHeader struct {
	At   int64  `json:"at"` // ms since 1970, by the sender's clock
	From string `json:"from"`
	App  string `json:"app"` // like "windows/0.3.0"; "" for the web UI
}

// opened is a clip, decrypted.
type opened struct {
	clipHeader
	Text string
}

type sealed struct {
	IV    string `json:"iv"`
	Data  string `json:"data"`
	Chars int    `json:"chars"`
}

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func seal(text string, key []byte, h clipHeader) (sealed, error) {
	aead, err := gcm(key)
	if err != nil {
		return sealed{}, err
	}
	iv := make([]byte, aead.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return sealed{}, err
	}
	head, err := json.Marshal(h)
	if err != nil {
		return sealed{}, err
	}
	data := aead.Seal(nil, iv, append(append(head, '\n'), text...), clipAAD)
	return sealed{IV: b64(iv), Data: b64(data), Chars: utf8.RuneCountInString(text)}, nil
}

// open decrypts a clip. maxAge is how far its time may be from now.
func open(iv, data string, key []byte, now time.Time, maxAge time.Duration) (opened, error) {
	aead, err := gcm(key)
	if err != nil {
		return opened{}, err
	}
	nonce, err1 := unb64(iv)
	box, err2 := unb64(data)
	if err1 != nil || err2 != nil || len(nonce) != aead.NonceSize() || len(box) < aead.Overhead() {
		return opened{}, errDecrypt
	}
	plain, err := aead.Open(nil, nonce, box, clipAAD)
	if err != nil || !utf8.Valid(plain) {
		return opened{}, errDecrypt
	}
	var h struct {
		At   *int64  `json:"at"`
		From *string `json:"from"`
		App  *string `json:"app"`
	}
	end := bytes.IndexByte(plain[:min(len(plain), maxHeader)], '\n')
	if end < 0 || json.Unmarshal(plain[:end], &h) != nil || h.At == nil || h.From == nil || h.App == nil {
		return opened{}, errDecrypt
	}
	if age := now.Sub(time.UnixMilli(*h.At)); age > maxAge || age < -maxAge {
		return opened{}, errStale
	}
	o := opened{clipHeader{At: *h.At, From: cleanName(*h.From)}, string(plain[end+1:])}
	if clipApp.MatchString(*h.App) {
		o.App = *h.App
	}
	return o, nil
}

var clipApp = regexp.MustCompile(`^[a-z0-9./_+-]{0,32}$`)

// maxName is how long a device's name may be, in characters: a longer one
// is cut, never refused (the server does the same).
const maxName = 24

// cleanName is a name without characters that don't show, cut to maxName.
func cleanName(s string) string {
	return cutName(printable(s))
}

// cutName cuts a name to maxName characters, without the spaces a cut can
// leave at its end.
func cutName(s string) string {
	r := []rune(s)
	if len(r) <= maxName {
		return s
	}
	return strings.TrimRight(string(r[:maxName]), " ")
}

// printable is text from a server without the characters that don't show:
// control characters, line breaks among them, and format characters. Printed
// as it came, a server's escape sequences could retitle the window, clear the
// screen or draw a prompt of its own.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// unb64 reads base64url with or without padding.
func unb64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// setupCode is what the web UI's Add device window gives a new device:
// `ccopy2-<base64url JSON>`, possibly inside a link (…#ccopy2-…).
type setupCode struct {
	URL     string
	Token   string
	Secret  []byte // opens the content key that the server hands out for the token
	Name    string
	Expires time.Time
	CA      []byte // the SHA-256 of the server's own CA certificate, if it uses it
}

func parseSetupCode(text string) (setupCode, error) {
	bad := errors.New("that isn't a setup code. Copy it from the web UI's Add device window (it starts with ccopy2-)")
	s := strings.TrimSpace(text)
	if i := strings.LastIndexByte(s, '#'); i >= 0 {
		s = s[i+1:]
	}
	raw, ok := strings.CutPrefix(s, "ccopy2-")
	if !ok {
		return setupCode{}, bad
	}
	js, err := unb64(raw)
	if err != nil {
		return setupCode{}, bad
	}
	var p struct {
		V int     `json:"v"`
		U string  `json:"u"`
		T string  `json:"t"`
		K string  `json:"k"`
		N *string `json:"n"`
		E float64 `json:"e"`
		C *string `json:"c"`
	}
	if json.Unmarshal(js, &p) != nil || p.V != 2 || !isServerURL(p.U) || p.T == "" || p.N == nil || !(p.E > 0 && p.E <= latestCode) ||
		strings.ContainsFunc(*p.N, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return setupCode{}, bad
	}
	secret, err := unb64(p.K)
	if err != nil || len(secret) != keyBytes {
		return setupCode{}, bad
	}
	var ca []byte
	if p.C != nil {
		// The Cloud's certificate is a public one.
		if ca, err = unb64(*p.C); err != nil || len(ca) != sha256.Size || p.U == cloudAddress {
			return setupCode{}, bad
		}
	}
	// A longer name (from a server that allows one) is cut, not refused.
	return setupCode{URL: p.U, Token: p.T, Secret: secret, Name: cutName(*p.N), Expires: time.Unix(int64(p.E), 0), CA: ca}, nil
}

// latestCode is a setup code's last second: the year 9999.
const latestCode = 253_402_300_799

const label = `[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?`

var serverURL = regexp.MustCompile(`^https://(\[[0-9a-f:.]+\]|` + label + `(?:\.` + label + `)*)(?::([1-9][0-9]{0,4}))?$`)

// isServerURL is whether s is a server's address exactly as a browser writes
// it: https://host[:port], in lower case, and nothing that could make it read
// as another one.
func isServerURL(s string) bool {
	m := serverURL.FindStringSubmatch(s)
	if m == nil || len(m[1]) > 253 {
		return false
	}
	// The Cloud's host and its subdomains, on any port, are the Cloud: only
	// at its own address, or a code for it would count as somebody's own
	// server, with no account to show and a certificate of its own.
	if (m[1] == cloudHost || strings.HasSuffix(m[1], "."+cloudHost)) && s != cloudAddress {
		return false
	}
	port, _ := strconv.Atoi(m[2])
	return m[2] == "" || port <= 65535 && port != 443
}
