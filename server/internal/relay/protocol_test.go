package relay

// The end-to-end encryption scheme (docs/protocol.md), checked against its
// published test vectors. The server itself only verifies sign-in
// signatures; this keeps the vectors honest for the clients that do the rest.

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

const (
	vecSecretHex  = "000102030405060708090a0b0c0d0e"
	vecSecret     = "000G-40R4-0M30-E209-185G-R38E"
	vecContentKey = "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA"
	vecChallenge  = "test-challenge"
	vecPlaintext  = "Hello, 世界 👋"
	vecHeader     = `{"at":1796000000000,"from":"Pixel 9","app":"android/0.3.0"}`
	vecIV         = "AAECAwQFBgcICQoL"
	vecData       = "aqe-gz-d-1h_MN8vl3vllcmJ1PjTNOgdQDFkareOnaUVov9iBh6NniuP558fHRUc5SjaARiNqtgHA3yE1gc048zLfhZKv66PpYNM3-Me4Po8EkTE8i1sfogVVi6aYw"

	kdfSalt     = "CrossCopyPaste"
	clipAAD     = "ccopy v2 clip"
	crockford32 = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

// crockfordDecode reads a secret as people type it: any case, with or
// without dashes and spaces, O for 0 and I or L for 1.
func crockfordDecode(s string) ([]byte, bool) {
	s = strings.NewReplacer("-", "", " ", "", "O", "0", "I", "1", "L", "1").Replace(strings.ToUpper(s))
	var out []byte
	var acc, bits uint
	for _, r := range s {
		i := strings.IndexRune(crockford32, r)
		if i < 0 {
			return nil, false
		}
		acc = acc<<5 | uint(i)
		bits += 5
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>bits))
		}
	}
	return out, len(out) == 15 && bits == 0
}

// The secret as people type it, and the clip vector.
func TestProtocolVectors(t *testing.T) {
	b64 := base64.RawURLEncoding
	want, _ := hex.DecodeString(vecSecretHex)
	for _, typed := range []string{vecSecret, strings.ToLower(strings.ReplaceAll(vecSecret, "-", " ")), strings.ReplaceAll(vecSecret, "0", "O")} {
		if got, ok := crockfordDecode(typed); !ok || !bytes.Equal(got, want) {
			t.Fatalf("decoding %q: %x %v", typed, got, ok)
		}
	}
	if _, ok := crockfordDecode(vecSecret[:len(vecSecret)-1]); ok {
		t.Fatal("a short secret decoded")
	}

	key, _ := base64.RawURLEncoding.DecodeString(vecContentKey)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	iv, _ := b64.DecodeString(vecIV)
	data, _ := b64.DecodeString(vecData)
	plain, err := gcm.Open(nil, iv, data, []byte(clipAAD))
	if err != nil || string(plain) != vecHeader+"\n"+vecPlaintext || len(vecHeader) >= headerSize {
		t.Fatalf("decrypting the vector: %q %v", plain, err)
	}
}

// The server accepts the vector's signature, so a client that matches the
// vectors can sign in.
func TestServerAcceptsVectorSignature(t *testing.T) {
	a, _, _ := newTestAuth()
	pub, _ := base64.RawURLEncoding.DecodeString(v2SelfPublicKey)
	sig, _ := base64.RawURLEncoding.DecodeString(v2SelfSignature)
	a.challenges[vecChallenge] = challenge{expires: a.now().Add(challengeTTL), account: "acct"}
	if err := a.VerifySignature(proofLogin, "acct", "1.2.3.4", pub, vecChallenge, sig); err != nil {
		t.Fatal(err)
	}
	if got := string(proofMessage(proofLogin, vecChallenge)); got != v2Challenge {
		t.Fatalf("the server signs %q", got)
	}
}

// docs/protocol.md, Test vectors: the unlock key, from the
// self-hosted secret or from a Cloud password through Argon2id; the sign-in
// and wrap keys from it; a passkey's wrap key from its PRF output; and the
// content key wrapped by each.
const (
	v2Challenge                  = "ccopy v2 login:test-challenge"
	v2WrapIV                     = "AAECAwQFBgcICQoL"
	v2SelfSeedHex                = "d9d03c2d6210decde938ddd327900333bc9049edc159be43e929763084a512d0"
	v2SelfPublicKey              = "cfgtw4MdXYDh4yXq11_wsHT1djeonaB7x0tHXef80Rg"
	v2SelfSignature              = "I6jOGwe6hP3-MMrrSb-bFb3z7d2ijI5gCgApey2wOGLnhZO8s4iP63TdVs-jl-2Hmf2-XKAJ5DMWDIiaRpW5CQ"
	v2SelfWrapHex                = "3574febf2a1cace9f7e6ae6b71ed58a64478de1072b6589a9ac86f0698759535"
	v2SelfWrapped                = "AAECAwQFBgcICQoL4x1L8IdFce-Vt-YInNICE46gw3KzvCY_2Nn_4K49wqyUi66idaiicix9Wsv4qai0"
	v2Password                   = "correct horse battery st\u00e4ple"
	v2SaltHex                    = "101112131415161718191a1b1c1d1e1f"
	v2UnlockHex                  = "0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0"
	v2CloudSeedHex               = "f2f0004abb5ef0a97d85c1438ecc3db4fb301023ab090ba10f0ebd940290dcd7"
	v2CloudPublicKey             = "3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY"
	v2CloudSignature             = "qk3yyxih2QtS_dNLU_zXgM23V5s1ocpSGCjzkpgautOjI29pqKDr-6wUtyHjLjBmqOCPTk7v9Dhl4JRX8fqFBw"
	v2CloudWrapHex               = "2cc0a8282b7cb7a9dbd0493900e80fcca8a7710b9042f68765348f7443a58cc4"
	v2CloudWrapped               = "AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY"
	v2BrowserPublic              = "BFFcPW6545a5BNP-yn9U_c0MwemXvzddylFa0KbDtANfRTa-OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q"
	v2PhonePublic                = "BB8UAUa_sbJR-E9N2-DUzc_Xev2YSpUg41eUAh-DErue7JlaCLH6dwTfPcwLUKlmUmP7dxH5X5-KRJxQluR8iSs"
	v2SharedHex                  = "4fe243908f378aa1c2a69538822e6ed908c3225d8692575507c649901245150a"
	v2PhoneWrapHex               = "5229f6ecde8964967004fbe1f67dae5d56e3b981d684a910ef36888c78805ce3"
	v2PhoneWrapped               = "AAECAwQFBgcICQoLCIFXn4YxGH3heyrfu4-mdeO8rwYjGgvGQKOii_uU4j1NfL1q8XeSsbuQPDfhMZeu"
	v2SetupSecretHex             = "606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f"
	v2SetupWrapHex               = "98a9af6c8abd3d4e2ab21d32cf79e95d3186c182a1e1b63bd82b33f60ea0902f"
	v2SetupWrapped               = "AAECAwQFBgcICQoLm554W_ilCxLpsgT8u_T6HJ9vw8a1p-3A6Is1qtdm9nxkvI-y-ts5ZZu3FRVtqVNy"
	v2PRFHex                     = "404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f"
	v2PasskeyWrapHex             = "b07aace778cb44012bb2a93c94b3f9cbb1bf732bde227af19841e03e8a029ad4"
	v2PasskeyWrapped             = "AAECAwQFBgcICQoLgTBHnuIyMAqqObX804zHxd9UYrmhBySz7wDKUHwKDkNROifiglfECAubR92mZRIg"
	v2ArgonM, v2ArgonT, v2ArgonP = 64 * 1024, 3, 4
)

func TestProtocolV2Vectors(t *testing.T) {
	b64 := base64.RawURLEncoding
	h := func(s string) []byte { b, _ := hex.DecodeString(s); return b }
	derive := func(ikm []byte, info string) []byte {
		k, err := hkdf.Key(sha256.New, ikm, []byte(kdfSalt), info, 32)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	content, _ := b64.DecodeString(vecContentKey)

	// checkWrap checks a wrap key and the content key wrapped with it, both
	// ways: wrapping with the vector's IV gives the vector, and unwrapping
	// the vector gives the content key.
	checkWrap := func(name string, key []byte, wantKeyHex, wantWrapped string) {
		t.Helper()
		if hex.EncodeToString(key) != wantKeyHex {
			t.Fatalf("%s wrap key %x", name, key)
		}
		block, _ := aes.NewCipher(key)
		gcm, _ := cipher.NewGCM(block)
		iv, _ := b64.DecodeString(v2WrapIV)
		if got := b64.EncodeToString(gcm.Seal(iv, iv, content, []byte("ccopy v2 wrap"))); got != wantWrapped {
			t.Fatalf("%s wrapped content key %s", name, got)
		}
		wrapped, _ := b64.DecodeString(wantWrapped)
		if len(wrapped) != 60 {
			t.Fatalf("%s wrapped content key is %d bytes", name, len(wrapped))
		}
		if plain, err := gcm.Open(nil, wrapped[:12], wrapped[12:], []byte("ccopy v2 wrap")); err != nil || !bytes.Equal(plain, content) {
			t.Fatalf("%s: unwrapping gave %x, %v", name, plain, err)
		}
	}
	checkSignIn := func(name string, unlock []byte, wantSeedHex, wantPublic, wantSig string) {
		t.Helper()
		seed := derive(unlock, "ccopy v2 login")
		if hex.EncodeToString(seed) != wantSeedHex {
			t.Fatalf("%s sign-in seed %x", name, seed)
		}
		priv := ed25519.NewKeyFromSeed(seed)
		pub := priv.Public().(ed25519.PublicKey)
		if b64.EncodeToString(pub) != wantPublic {
			t.Fatalf("%s sign-in public key %s", name, b64.EncodeToString(pub))
		}
		sig := ed25519.Sign(priv, []byte(v2Challenge))
		if b64.EncodeToString(sig) != wantSig || !ed25519.Verify(pub, []byte(v2Challenge), sig) {
			t.Fatalf("%s signature %s", name, b64.EncodeToString(sig))
		}
	}

	// Self-hosted: the secret is the unlock key.
	secret, _ := crockfordDecode(vecSecret)
	checkSignIn("self-hosted", secret, v2SelfSeedHex, v2SelfPublicKey, v2SelfSignature)
	checkWrap("self-hosted", derive(secret, "ccopy v2 wrap"), v2SelfWrapHex, v2SelfWrapped)

	// Cloud: Argon2id of the password (already NFC here).
	unlock := argon2.IDKey([]byte(v2Password), h(v2SaltHex), v2ArgonT, v2ArgonM, v2ArgonP, 32)
	if hex.EncodeToString(unlock) != v2UnlockHex {
		t.Fatalf("unlock key %x", unlock)
	}
	checkSignIn("cloud", unlock, v2CloudSeedHex, v2CloudPublicKey, v2CloudSignature)
	checkWrap("cloud", derive(unlock, "ccopy v2 wrap"), v2CloudWrapHex, v2CloudWrapped)

	// A passkey: its PRF output makes its own wrap key.
	checkWrap("passkey", derive(h(v2PRFHex), "ccopy v2 passkey"), v2PasskeyWrapHex, v2PasskeyWrapped)

	// A setup code: its one-time secret makes a wrap key.
	checkWrap("setup code", derive(h(v2SetupSecretHex), "ccopy v2 setup"), v2SetupWrapHex, v2SetupWrapped)

	// A phone unlocking a browser: both key pairs make the same wrap key.
	pair := func(first byte) *ecdh.PrivateKey {
		d := make([]byte, 32)
		for i := range d {
			d[i] = first + byte(i)
		}
		k, err := ecdh.P256().NewPrivateKey(d)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	browser, phone := pair(1), pair(33)
	if b64.EncodeToString(browser.PublicKey().Bytes()) != v2BrowserPublic || b64.EncodeToString(phone.PublicKey().Bytes()) != v2PhonePublic {
		t.Fatal("public keys")
	}
	shared, err := phone.ECDH(browser.PublicKey())
	if err != nil || hex.EncodeToString(shared) != v2SharedHex {
		t.Fatalf("shared %x, %v", shared, err)
	}
	ikm := slices.Concat(shared, browser.PublicKey().Bytes(), phone.PublicKey().Bytes())
	checkWrap("phone", derive(ikm, "ccopy v2 unlock"), v2PhoneWrapHex, v2PhoneWrapped)
}
