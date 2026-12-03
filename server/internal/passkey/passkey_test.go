package passkey

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"crosscopypaste/server/internal/passkey/passkeytest"
)

var rp = &RP{ID: "crosscopypaste.com", Name: "Cross Copy Paste", Origins: []string{"https://crosscopypaste.com"}}

const origin = "https://crosscopypaste.com"

func TestRegisterAndSignIn(t *testing.T) {
	for _, alg := range []int{passkeytest.ES256, passkeytest.EdDSA, passkeytest.RS256} {
		a := passkeytest.New(alg)
		a.User = []byte("account-1")
		cred, err := rp.VerifyRegistration(a.Create(rp.ID, origin, "c1"), "c1")
		if err != nil {
			t.Fatalf("alg %d: register: %v", alg, err)
		}
		if !bytes.Equal(cred.ID, a.ID) || !cred.Backup || cred.Attachment != "platform" || len(cred.Transports) != 2 {
			t.Fatalf("alg %d: credential %+v", alg, cred)
		}
		as, err := ParseAssertion(a.Get(rp.ID, origin, "c2"))
		if err != nil {
			t.Fatal(err)
		}
		if as.Challenge != "c2" || string(as.UserHandle) != "account-1" || !bytes.Equal(as.CredentialID, a.ID) {
			t.Fatalf("alg %d: assertion %+v", alg, as)
		}
		if _, err := rp.VerifyAssertion(as, "c2", cred); err != nil {
			t.Fatalf("alg %d: sign in: %v", alg, err)
		}
	}
}

func TestRefusals(t *testing.T) {
	a := passkeytest.New(passkeytest.ES256)
	cred, err := rp.VerifyRegistration(a.Create(rp.ID, origin, "c1"), "c1")
	if err != nil {
		t.Fatal(err)
	}
	other := passkeytest.New(passkeytest.ES256)
	otherCred, _ := rp.VerifyRegistration(other.Create(rp.ID, origin, "c1"), "c1")

	signIn := func(raw []byte, challenge string, c Credential) error {
		as, err := ParseAssertion(raw)
		if err != nil {
			return err
		}
		_, err = rp.VerifyAssertion(as, challenge, c)
		return err
	}
	cases := map[string]error{
		"another site's passkey":   signIn(a.Get("evil.example", origin, "c"), "c", cred),
		"from another origin":      signIn(a.Get(rp.ID, "https://evil.example", "c"), "c", cred),
		"for another request":      signIn(a.Get(rp.ID, origin, "old"), "c", cred),
		"no challenge":             signIn(a.Get(rp.ID, origin, ""), "", cred),
		"someone else's key":       signIn(a.Get(rp.ID, origin, "c"), "c", otherCred),
		"registration for another": func() error { _, err := rp.VerifyRegistration(a.Create(rp.ID, origin, "old"), "c"); return err }(),
		"registration elsewhere":   func() error { _, err := rp.VerifyRegistration(a.Create("evil.example", origin, "c"), "c"); return err }(),
	}
	for name, err := range cases {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// Without user verification (fingerprint, face or PIN).
	a.Flags &^= passkeytest.FlagUV
	if err := signIn(a.Get(rp.ID, origin, "c"), "c", cred); err == nil {
		t.Error("accepted without user verification")
	}
	a.Flags |= passkeytest.FlagUV

	// A forged signature.
	raw := a.Get(rp.ID, origin, "c")
	var m map[string]any
	json.Unmarshal(raw, &m)
	resp := m["response"].(map[string]any)
	sig, _ := unb64(resp["signature"].(string))
	sig[len(sig)-1] ^= 1
	resp["signature"] = b64(sig)
	raw, _ = json.Marshal(m)
	if err := signIn(raw, "c", cred); err == nil {
		t.Error("accepted a forged signature")
	}

	// The PRF output must never be sent.
	m["clientExtensionResults"] = map[string]any{"prf": map[string]any{"results": map[string]any{"first": "AAAA"}}}
	raw, _ = json.Marshal(m)
	if _, err := ParseAssertion(raw); err != errPRF {
		t.Errorf("PRF results: %v", err)
	}
	m["clientExtensionResults"] = map[string]any{"prf": map[string]any{"enabled": true}}
	raw, _ = json.Marshal(m)
	if _, err := ParseAssertion(raw); err == errPRF {
		t.Error("refused prf.enabled, which isn't secret")
	}
}

func TestSignCount(t *testing.T) {
	a := passkeytest.New(passkeytest.ES256)
	a.Count = 5
	cred, _ := rp.VerifyRegistration(a.Create(rp.ID, origin, "c"), "c")
	as, _ := ParseAssertion(a.Get(rp.ID, origin, "c")) // 6
	n, err := rp.VerifyAssertion(as, "c", cred)
	if err != nil || n != 6 {
		t.Fatalf("count %d, %v", n, err)
	}
	cred.SignCount = n
	a.Count = 5 // a copy, behind
	as, _ = ParseAssertion(a.Get(rp.ID, origin, "c"))
	if _, err := rp.VerifyAssertion(as, "c", cred); err == nil || !strings.Contains(err.Error(), "copied") {
		t.Fatalf("a count going backwards: %v", err)
	}
}

func TestCBORLimits(t *testing.T) {
	bad := [][]byte{
		{},
		{0x5f},       // indefinite byte string
		{0x42, 0x01}, // short byte string
		{0x9b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, // a huge array
		{0xa1, 0x01},                   // map missing its value
		{0xa2, 0x01, 0x01, 0x01, 0x02}, // duplicate key
		{0xf9, 0x00, 0x00},             // a float
		{0xc0, 0x00},                   // a tag
		bytes.Repeat([]byte{0x81}, 40), // nested too deep
	}
	for _, b := range bad {
		if _, _, err := decodeCBOR(b); err == nil {
			t.Errorf("% x: accepted", b)
		}
	}
	v, rest, err := decodeCBOR([]byte{0xa2, 0x20, 0x41, 0x07, 0x61, 0x61, 0xf5, 0x00})
	if err != nil || len(rest) != 1 {
		t.Fatal(err)
	}
	m := v.(map[any]any)
	if b, _ := m[int64(-1)].([]byte); len(b) != 1 || b[0] != 7 || m["a"] != true {
		t.Fatalf("%v", m)
	}
}

func TestName(t *testing.T) {
	c := Credential{AAGUID: []byte{0xea, 0x9b, 0x8d, 0x66, 0x4d, 0x01, 0x1d, 0x21, 0x3c, 0xe4, 0xb6, 0xb4, 0x8c, 0xb5, 0x75, 0xd4}, Backup: true}
	if n := Name(c, ""); n != "Google Password Manager" {
		t.Error(n)
	}
	c.AAGUID = make([]byte, 16)
	if n := Name(c, "Mozilla/5.0 (Windows NT 10.0; Win64; x64)"); n != "Passkey on Windows" {
		t.Error(n)
	}
	c.Backup, c.Attachment = false, "cross-platform"
	if n := Name(c, ""); n != "Security key" {
		t.Error(n)
	}
}

func TestBrowserNames(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36":                        "Chrome on Windows",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36 Edg/146.0.0.0":          "Edge on Windows",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/27.0 Safari/605.1.15":                  "Safari on Mac",
		"Mozilla/5.0 (X11; Linux x86_64; rv:150.0) Gecko/20100101 Firefox/150.0":                                                                 "Firefox on Linux",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 27_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/146.0 Mobile/15E148 Safari/604.1": "Chrome on iPhone",
		"": "A browser", "curl/8": "A browser",
	} {
		if got := Browser(ua); got != want {
			t.Errorf("%q: %q, want %q", ua, got, want)
		}
	}
}
