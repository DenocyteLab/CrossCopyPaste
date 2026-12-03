// Package passkey checks WebAuthn passkeys (https://www.w3.org/TR/webauthn-3/)
// for Cross Copy Paste Cloud: registering one, and signing in (or confirming
// something) with one.
//
// Only what the Cloud needs is here: discoverable credentials with user
// verification, "none" attestation (what a passkey is stored in isn't
// checked, only that it signs), and ES256, EdDSA and RS256 keys. Everything
// uses Go's own crypto.
//
// The passkey's PRF output, which wraps the content key, never reaches the
// server: clients leave clientExtensionResults out, and a response that
// carries PRF results is refused so such a mistake shows up at once.
package passkey

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"
)

// Timeout is how long a browser may take, in the options sent to it; the
// server's challenges last a little longer.
const Timeout = 2 * time.Minute

// COSE algorithms (https://www.iana.org/assignments/cose).
const (
	algEdDSA = -8
	algES256 = -7
	algRS256 = -257
)

// RP is the relying party: who passkeys are made for.
type RP struct {
	ID      string   // the domain, e.g. crosscopypaste.com
	Name    string   // shown by some authenticators
	Origins []string // where pages that may use the passkeys live, e.g. https://crosscopypaste.com
}

// User is the account a passkey is made for.
type User struct {
	ID   []byte // the user handle: the account's ID, never anything personal
	Name string // the email address, which password managers show
}

// Credential is what the server keeps for a passkey.
type Credential struct {
	ID         []byte   // the credential ID
	PublicKey  []byte   // a COSE_Key
	SignCount  uint32   // 0 for most passkeys, which don't count
	AAGUID     []byte   // what kind of authenticator (16 bytes; zeros if it won't say)
	Backup     bool     // backup eligible: synced, rather than bound to one device
	Transports []string // hints for the browser, as the authenticator gave them
	Attachment string   // "platform" or "cross-platform", as the browser said (may be "")
}

var (
	ErrUnknown   = errors.New("that passkey isn't one this account has")
	errMalformed = errors.New("the passkey's answer isn't valid")
	errPRF       = errors.New("send the passkey's answer without clientExtensionResults: its PRF output must stay on the device")
)

type descriptor struct {
	Type       string   `json:"type"`
	ID         string   `json:"id"`
	Transports []string `json:"transports,omitempty"`
}

func descriptors(creds []Credential) []descriptor {
	out := make([]descriptor, 0, len(creds))
	for _, c := range creds {
		out = append(out, descriptor{Type: "public-key", ID: b64(c.ID), Transports: c.Transports})
	}
	return out
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// CreationOptions are the PublicKeyCredentialCreationOptions for a new
// passkey, in WebAuthn's JSON form (binary values as base64url). exclude are
// the account's passkeys, so the same authenticator isn't added twice.
func (rp *RP) CreationOptions(challenge string, u User, exclude []Credential) map[string]any {
	return map[string]any{
		"rp":        map[string]any{"id": rp.ID, "name": rp.Name},
		"user":      map[string]any{"id": b64(u.ID), "name": u.Name, "displayName": u.Name},
		"challenge": challenge,
		"pubKeyCredParams": []map[string]any{
			{"type": "public-key", "alg": algEdDSA},
			{"type": "public-key", "alg": algES256},
			{"type": "public-key", "alg": algRS256},
		},
		"timeout":            Timeout.Milliseconds(),
		"excludeCredentials": descriptors(exclude),
		"authenticatorSelection": map[string]any{
			"residentKey":        "required",
			"requireResidentKey": true,
			"userVerification":   "required",
		},
		"attestation": "none",
	}
}

// RequestOptions are the PublicKeyCredentialRequestOptions for signing in
// (allow empty: any of this site's passkeys) or confirming something
// (allow: the account's passkeys).
func (rp *RP) RequestOptions(challenge string, allow []Credential) map[string]any {
	return map[string]any{
		"challenge":        challenge,
		"rpId":             rp.ID,
		"timeout":          Timeout.Milliseconds(),
		"userVerification": "required",
		"allowCredentials": descriptors(allow),
	}
}

// response is a PublicKeyCredential in WebAuthn's JSON form
// (RegistrationResponseJSON or AuthenticationResponseJSON).
type response struct {
	ID         string `json:"id"`
	RawID      string `json:"rawId"`
	Type       string `json:"type"`
	Attachment string `json:"authenticatorAttachment"`
	Response   struct {
		ClientDataJSON    string   `json:"clientDataJSON"`
		AttestationObject string   `json:"attestationObject"`
		Transports        []string `json:"transports"`
		AuthenticatorData string   `json:"authenticatorData"`
		Signature         string   `json:"signature"`
		UserHandle        *string  `json:"userHandle"`
	} `json:"response"`
	Extensions json.RawMessage `json:"clientExtensionResults"`
}

func parseResponse(raw []byte) (*response, []byte, error) {
	var r response
	if err := json.Unmarshal(raw, &r); err != nil || r.Type != "public-key" {
		return nil, nil, errMalformed
	}
	if carriesPRF(r.Extensions) {
		return nil, nil, errPRF
	}
	id, err := unb64(r.RawID)
	if err != nil || len(id) == 0 || len(id) > 1023 || r.ID != b64(id) {
		return nil, nil, errMalformed
	}
	return &r, id, nil
}

// carriesPRF reports whether clientExtensionResults has PRF results in it.
func carriesPRF(ext json.RawMessage) bool {
	var m struct {
		PRF *struct {
			Results json.RawMessage `json:"results"`
		} `json:"prf"`
	}
	if len(ext) == 0 || json.Unmarshal(ext, &m) != nil {
		return false
	}
	return m.PRF != nil && len(m.PRF.Results) > 0 && string(m.PRF.Results) != "null"
}

// unb64 reads base64url, with or without padding.
func unb64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

func (rp *RP) checkClientData(raw []byte, typ, challenge string) error {
	var c clientData
	if err := json.Unmarshal(raw, &c); err != nil {
		return errMalformed
	}
	switch {
	case c.Type != typ:
		return errMalformed
	case challenge == "" || c.Challenge != challenge:
		return errors.New("the passkey answered a different request: try again")
	case !slices.Contains(rp.Origins, c.Origin):
		return fmt.Errorf("passkeys for %s can't be used from %q", rp.ID, c.Origin)
	case c.CrossOrigin:
		return errors.New("passkeys can't be used from inside another site's page")
	}
	return nil
}

// Authenticator data flags.
const (
	flagUP = 1 << 0 // user present
	flagUV = 1 << 2 // user verified
	flagBE = 1 << 3 // backup eligible
	flagBS = 1 << 4 // backed up
	flagAT = 1 << 6 // attested credential data follows
	flagED = 1 << 7 // extensions follow
)

type authData struct {
	flags     byte
	signCount uint32
	aaguid    []byte
	credID    []byte
	publicKey []byte
}

func (rp *RP) parseAuthData(b []byte, attested bool) (authData, error) {
	if len(b) < 37 {
		return authData{}, errMalformed
	}
	want := sha256.Sum256([]byte(rp.ID))
	if !bytes.Equal(b[:32], want[:]) {
		return authData{}, fmt.Errorf("that passkey isn't for %s", rp.ID)
	}
	a := authData{flags: b[32], signCount: binary.BigEndian.Uint32(b[33:37])}
	if a.flags&flagUP == 0 || a.flags&flagUV == 0 {
		return authData{}, errors.New("the passkey didn't check it was you (fingerprint, face or PIN): try again")
	}
	if a.flags&flagBS != 0 && a.flags&flagBE == 0 {
		return authData{}, errMalformed
	}
	rest := b[37:]
	if attested != (a.flags&flagAT != 0) {
		return authData{}, errMalformed
	}
	if attested {
		if len(rest) < 18 {
			return authData{}, errMalformed
		}
		a.aaguid = rest[:16:16]
		n := int(binary.BigEndian.Uint16(rest[16:18]))
		rest = rest[18:]
		if n == 0 || n > 1023 || len(rest) < n {
			return authData{}, errMalformed
		}
		a.credID, rest = rest[:n:n], rest[n:]
		_, after, err := decodeCBOR(rest)
		if err != nil {
			return authData{}, errMalformed
		}
		a.publicKey = rest[: len(rest)-len(after) : len(rest)-len(after)]
		rest = after
	}
	if a.flags&flagED != 0 {
		v, after, err := decodeCBOR(rest)
		if _, isMap := v.(map[any]any); err != nil || !isMap {
			return authData{}, errMalformed
		}
		rest = after
	}
	if len(rest) != 0 {
		return authData{}, errMalformed
	}
	return a, nil
}

// VerifyRegistration checks a new passkey (a RegistrationResponseJSON) made
// for challenge, and returns what to keep.
func (rp *RP) VerifyRegistration(raw []byte, challenge string) (Credential, error) {
	r, id, err := parseResponse(raw)
	if err != nil {
		return Credential{}, err
	}
	cd, err := unb64(r.Response.ClientDataJSON)
	if err != nil {
		return Credential{}, errMalformed
	}
	if err := rp.checkClientData(cd, "webauthn.create", challenge); err != nil {
		return Credential{}, err
	}
	ao, err := unb64(r.Response.AttestationObject)
	if err != nil {
		return Credential{}, errMalformed
	}
	v, rest, err := decodeCBOR(ao)
	obj, isMap := v.(map[any]any)
	if err != nil || !isMap || len(rest) != 0 {
		return Credential{}, errMalformed
	}
	// The attestation statement (obj["fmt"], obj["attStmt"]) isn't checked:
	// the options ask for none, and nothing here depends on the maker.
	ad, isBytes := obj["authData"].([]byte)
	if !isBytes {
		return Credential{}, errMalformed
	}
	a, err := rp.parseAuthData(ad, true)
	if err != nil {
		return Credential{}, err
	}
	if !bytes.Equal(a.credID, id) {
		return Credential{}, errMalformed
	}
	if _, _, err := parseKey(a.publicKey); err != nil {
		return Credential{}, err
	}
	var transports []string
	for _, t := range r.Response.Transports {
		if len(transports) < 8 && len(t) <= 32 {
			transports = append(transports, t)
		}
	}
	attachment := r.Attachment
	if attachment != "platform" && attachment != "cross-platform" {
		attachment = ""
	}
	return Credential{
		ID:         bytes.Clone(id),
		PublicKey:  bytes.Clone(a.publicKey),
		SignCount:  a.signCount,
		AAGUID:     bytes.Clone(a.aaguid),
		Backup:     a.flags&flagBE != 0,
		Transports: transports,
		Attachment: attachment,
	}, nil
}

// Assertion is a passkey's answer to a sign-in (or confirming) request,
// parsed but not yet checked.
type Assertion struct {
	CredentialID []byte
	UserHandle   []byte // which account, for a discoverable passkey
	Challenge    string // the request it answers
	clientData   []byte
	authData     []byte
	signature    []byte
}

// ParseAssertion reads an AuthenticationResponseJSON, so the server can find
// the passkey and the request it answers; VerifyAssertion then checks it.
func ParseAssertion(raw []byte) (*Assertion, error) {
	r, id, err := parseResponse(raw)
	if err != nil {
		return nil, err
	}
	a := &Assertion{CredentialID: id}
	if a.clientData, err = unb64(r.Response.ClientDataJSON); err != nil {
		return nil, errMalformed
	}
	if a.authData, err = unb64(r.Response.AuthenticatorData); err != nil {
		return nil, errMalformed
	}
	if a.signature, err = unb64(r.Response.Signature); err != nil || len(a.signature) == 0 {
		return nil, errMalformed
	}
	if r.Response.UserHandle != nil {
		if a.UserHandle, err = unb64(*r.Response.UserHandle); err != nil {
			return nil, errMalformed
		}
	}
	var c clientData
	if err := json.Unmarshal(a.clientData, &c); err != nil {
		return nil, errMalformed
	}
	a.Challenge = c.Challenge
	return a, nil
}

// VerifyAssertion checks an assertion answers challenge and is signed by the
// passkey c. It returns the passkey's new signature count.
func (rp *RP) VerifyAssertion(a *Assertion, challenge string, c Credential) (uint32, error) {
	if !bytes.Equal(a.CredentialID, c.ID) {
		return 0, ErrUnknown
	}
	if err := rp.checkClientData(a.clientData, "webauthn.get", challenge); err != nil {
		return 0, err
	}
	ad, err := rp.parseAuthData(a.authData, false)
	if err != nil {
		return 0, err
	}
	alg, pub, err := parseKey(c.PublicKey)
	if err != nil {
		return 0, err
	}
	cdHash := sha256.Sum256(a.clientData)
	signed := append(bytes.Clone(a.authData), cdHash[:]...)
	if !verify(alg, pub, signed, a.signature) {
		return 0, errors.New("the passkey's signature isn't right")
	}
	// A counting authenticator's count only goes up; if it doesn't, the
	// passkey may have been copied.
	if (ad.signCount != 0 || c.SignCount != 0) && ad.signCount <= c.SignCount {
		return 0, errors.New("this passkey's signature count went backwards, so it may have been copied: use another passkey or your password")
	}
	return ad.signCount, nil
}

// parseKey reads a COSE_Key (RFC 9052, RFC 9053) this package can use.
func parseKey(raw []byte) (int64, crypto.PublicKey, error) {
	v, rest, err := decodeCBOR(raw)
	m, isMap := v.(map[any]any)
	if err != nil || !isMap || len(rest) != 0 {
		return 0, nil, errMalformed
	}
	num := func(k int64) int64 { n, _ := m[k].(int64); return n }
	byts := func(k int64) []byte { b, _ := m[k].([]byte); return b }
	unsupported := errors.New("that kind of passkey isn't supported: try another, or a password manager")
	kty, alg := num(1), num(3)
	switch {
	case kty == 2 && alg == algES256 && num(-1) == 1: // EC2, P-256
		x, y := byts(-2), byts(-3)
		if len(x) != 32 || len(y) != 32 {
			return 0, nil, errMalformed
		}
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
		if err != nil {
			return 0, nil, errMalformed
		}
		return alg, pub, nil
	case kty == 1 && alg == algEdDSA && num(-1) == 6: // OKP, Ed25519
		x := byts(-2)
		if len(x) != ed25519.PublicKeySize {
			return 0, nil, errMalformed
		}
		return alg, ed25519.PublicKey(bytes.Clone(x)), nil
	case kty == 3 && alg == algRS256:
		n, e := byts(-1), byts(-2)
		if len(n) < 256 || len(n) > 1024 || len(e) == 0 || len(e) > 4 {
			return 0, nil, unsupported
		}
		exp := new(big.Int).SetBytes(e)
		if exp.Int64() < 3 || exp.Int64()%2 == 0 {
			return 0, nil, errMalformed
		}
		return alg, &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exp.Int64())}, nil
	}
	return 0, nil, unsupported
}

func verify(alg int64, pub crypto.PublicKey, data, sig []byte) bool {
	h := sha256.Sum256(data)
	switch alg {
	case algES256:
		return ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), h[:], sig)
	case algEdDSA:
		return ed25519.Verify(pub.(ed25519.PublicKey), data, sig)
	case algRS256:
		return rsa.VerifyPKCS1v15(pub.(*rsa.PublicKey), crypto.SHA256, h[:], sig) == nil
	}
	return false
}

// ChallengeOf is the challenge a passkey's answer (either kind) says it
// answers, so the server can find the request it belongs to; "" if there's
// none. Nothing is checked yet.
func ChallengeOf(raw []byte) string {
	var r response
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	cd, err := unb64(r.Response.ClientDataJSON)
	if err != nil {
		return ""
	}
	var c clientData
	if json.Unmarshal(cd, &c) != nil {
		return ""
	}
	return c.Challenge
}
