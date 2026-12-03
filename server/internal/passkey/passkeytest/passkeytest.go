// Package passkeytest is a software authenticator, standing in for a phone
// or a password manager in tests. It makes passkeys and signs with them the
// way browsers report it (WebAuthn's JSON forms).
package passkeytest

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"sort"
)

// COSE algorithms.
const (
	EdDSA = -8
	ES256 = -7
	RS256 = -257
)

// Authenticator data flags.
const (
	FlagUP = 1 << 0
	FlagUV = 1 << 2
	FlagBE = 1 << 3
	FlagBS = 1 << 4
	FlagAT = 1 << 6
)

// Authenticator holds one passkey.
type Authenticator struct {
	Alg    int
	Signer crypto.Signer
	ID     []byte // the credential ID
	AAGUID []byte
	Count  uint32 // 0: it doesn't count signatures
	Flags  byte
	User   []byte // the user handle, from the creation options
}

// New makes a synced passkey (backed up, with user verification) using alg.
func New(alg int) *Authenticator {
	var s crypto.Signer
	var err error
	switch alg {
	case ES256:
		s, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case EdDSA:
		_, s, err = ed25519.GenerateKey(rand.Reader)
	case RS256:
		s, err = rsa.GenerateKey(rand.Reader, 2048)
	default:
		panic("passkeytest: unknown algorithm")
	}
	if err != nil {
		panic(err)
	}
	id := make([]byte, 20)
	rand.Read(id)
	return &Authenticator{Alg: alg, Signer: s, ID: id, AAGUID: make([]byte, 16), Flags: FlagUP | FlagUV | FlagBE | FlagBS}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// Encode is a small CBOR encoder (ints, byte and text strings, maps, bools).
func Encode(v any) []byte {
	var out []byte
	head := func(major byte, n uint64) {
		switch {
		case n < 24:
			out = append(out, major<<5|byte(n))
		case n < 1<<8:
			out = append(out, major<<5|24, byte(n))
		case n < 1<<16:
			out = append(out, major<<5|25)
			out = binary.BigEndian.AppendUint16(out, uint16(n))
		default:
			out = append(out, major<<5|26)
			out = binary.BigEndian.AppendUint32(out, uint32(n))
		}
	}
	switch x := v.(type) {
	case int:
		if x >= 0 {
			head(0, uint64(x))
		} else {
			head(1, uint64(-1-x))
		}
	case []byte:
		head(2, uint64(len(x)))
		out = append(out, x...)
	case string:
		head(3, uint64(len(x)))
		out = append(out, x...)
	case map[any]any:
		head(5, uint64(len(x)))
		keys := make([]any, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return string(Encode(keys[i])) < string(Encode(keys[j])) })
		for _, k := range keys {
			out = append(out, Encode(k)...)
			out = append(out, Encode(x[k])...)
		}
	case bool:
		if x {
			out = append(out, 0xf5)
		} else {
			out = append(out, 0xf4)
		}
	default:
		panic("passkeytest: can't encode")
	}
	return out
}

func (a *Authenticator) coseKey() []byte {
	switch k := a.Signer.Public().(type) {
	case *ecdsa.PublicKey:
		b, _ := k.Bytes()
		return Encode(map[any]any{1: 2, 3: ES256, -1: 1, -2: b[1:33], -3: b[33:]})
	case ed25519.PublicKey:
		return Encode(map[any]any{1: 1, 3: EdDSA, -1: 6, -2: []byte(k)})
	case *rsa.PublicKey:
		return Encode(map[any]any{1: 3, 3: RS256, -1: k.N.Bytes(), -2: big.NewInt(int64(k.E)).Bytes()})
	}
	panic("passkeytest: key")
}

func authData(rpID string, flags byte, count uint32) []byte {
	h := sha256.Sum256([]byte(rpID))
	return binary.BigEndian.AppendUint32(append(h[:], flags), count)
}

func clientData(typ, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

// Create answers navigator.credentials.create(): a RegistrationResponseJSON.
func (a *Authenticator) Create(rpID, origin, challenge string) []byte {
	ad := authData(rpID, a.Flags|FlagAT, a.Count)
	ad = append(ad, a.AAGUID...)
	ad = binary.BigEndian.AppendUint16(ad, uint16(len(a.ID)))
	ad = append(ad, a.ID...)
	ad = append(ad, a.coseKey()...)
	ao := Encode(map[any]any{"fmt": "none", "attStmt": map[any]any{}, "authData": ad})
	out, _ := json.Marshal(map[string]any{
		"id": b64(a.ID), "rawId": b64(a.ID), "type": "public-key", "authenticatorAttachment": "platform",
		"response":               map[string]any{"clientDataJSON": b64(clientData("webauthn.create", challenge, origin)), "attestationObject": b64(ao), "transports": []string{"internal", "hybrid"}},
		"clientExtensionResults": map[string]any{},
	})
	return out
}

// Get answers navigator.credentials.get(): an AuthenticationResponseJSON.
func (a *Authenticator) Get(rpID, origin, challenge string) []byte {
	if a.Count != 0 {
		a.Count++
	}
	ad := authData(rpID, a.Flags, a.Count)
	cd := clientData("webauthn.get", challenge, origin)
	h := sha256.Sum256(cd)
	msg := append(bytes.Clone(ad), h[:]...)
	var sig []byte
	var err error
	if a.Alg == EdDSA {
		sig, err = a.Signer.Sign(rand.Reader, msg, crypto.Hash(0))
	} else {
		d := sha256.Sum256(msg)
		sig, err = a.Signer.Sign(rand.Reader, d[:], crypto.SHA256)
	}
	if err != nil {
		panic(err)
	}
	out, _ := json.Marshal(map[string]any{
		"id": b64(a.ID), "rawId": b64(a.ID), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64(cd), "authenticatorData": b64(ad), "signature": b64(sig), "userHandle": b64(a.User)},
	})
	return out
}
