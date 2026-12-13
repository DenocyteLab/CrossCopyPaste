package owner_test

import (
	"crypto/ed25519"
	"net/http"
	"strings"
	"testing"
	"time"

	"crosscopypaste/server/internal/auth"
	"crosscopypaste/server/internal/relaytest"
	"crosscopypaste/server/internal/store"
)

// A browser that stays signed in signs in again with a key of its own, not
// the account's; signed out from the list, that key opens nothing.
func TestStaySignedInWithItsOwnKey(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	resp, body := e.signIn(e.key)
	relaytest.Expect(t, resp, body, http.StatusOK)
	browserPub, browserKey, _ := ed25519.GenerateKey(nil)

	resp, body = e.Web("POST", "/api/browsers/keep", map[string]string{"publicKey": "short"})
	relaytest.Expect(t, resp, body, http.StatusBadRequest)
	resp, body = e.Web("POST", "/api/browsers/keep", map[string]string{"publicKey": relaytest.B64URL(browserPub)})
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	// Its key can't be replaced: by someone with only its cookies, say.
	otherPub, otherKey, _ := ed25519.GenerateKey(nil)
	resp, body = e.Web("POST", "/api/browsers/keep", map[string]string{"publicKey": relaytest.B64URL(otherPub)})
	relaytest.Expect(t, resp, body, http.StatusConflict)

	again := func(key ed25519.PrivateKey, purpose string) (*http.Response, string) {
		signed := e.signedChallengeFor(purpose, key)
		return e.Web("POST", "/api/login", map[string]any{"challenge": signed["challenge"], "signature": signed["signature"], "again": true})
	}
	e.Clock.Advance(store.SessionIdle) // the session ended
	if e.Status().SignedIn {
		t.Fatal("still signed in")
	}
	// The account's own key doesn't do, nor the one that came too late:
	// only this browser's.
	resp, body = again(e.key, auth.ProofAgain)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	resp, body = again(otherKey, auth.ProofAgain)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	e.Clock.Advance(auth.LoginRetryDelay)
	resp, body = again(browserKey, auth.ProofLogin)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	e.Clock.Advance(auth.LoginRetryDelay)
	resp, body = again(browserKey, auth.ProofAgain)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if strings.Contains(body, "wrappedKey") {
		t.Fatalf("signing in again gave the wrapped key: %s", body)
	}
	if !e.Status().SignedIn {
		t.Fatal("not signed in again")
	}

	// Signed out from the list: for good.
	resp, body = e.Web("GET", "/api/browsers", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	id := relaytest.Decode[struct {
		Browsers []struct{ ID string } `json:"browsers"`
	}](t, body).Browsers[0].ID
	resp, body = e.Web("DELETE", "/api/browsers/"+id, nil)
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	resp, body = again(browserKey, auth.ProofAgain)
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
	if !strings.Contains(body, "signed out") {
		t.Fatalf("signed out: %s", body)
	}
}

// A browser says it stays signed in as it signs in (or unlocks with the
// password), not later: a session's cookies alone can't make it last.
func TestKeepOnlyRightAfterSigningIn(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	resp, body := e.signIn(e.key)
	relaytest.Expect(t, resp, body, http.StatusOK)
	pub, _, _ := ed25519.GenerateKey(nil)
	keep := func() (*http.Response, string) {
		return e.Web("POST", "/api/browsers/keep", map[string]string{"publicKey": relaytest.B64URL(pub)})
	}
	e.Clock.Advance(store.KeepAfterSignIn)
	resp, body = keep()
	relaytest.Expect(t, resp, body, http.StatusConflict)
	// Unlocking with the password (after a passkey that couldn't) is as good
	// as signing in: the browser may still stay signed in then.
	resp, body = e.Web("POST", "/api/key", e.signedChallengeFor(auth.ProofKey, e.key))
	relaytest.Expect(t, resp, body, http.StatusOK)
	resp, body = keep()
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	resp, body = e.signIn(e.key)
	relaytest.Expect(t, resp, body, http.StatusOK)
	e.Clock.Advance(store.KeepAfterSignIn - time.Minute)
	resp, body = keep()
	relaytest.Expect(t, resp, body, http.StatusNoContent)
}

// The content key wrapped by the password comes only with proof of the
// password, for a browser and for an app.
func TestWrappedKeyForProof(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	resp, body := e.signIn(e.key)
	relaytest.Expect(t, resp, body, http.StatusOK)

	resp, body = e.Web("POST", "/api/key", e.signedChallengeFor(auth.ProofLogin, e.key))
	relaytest.Expect(t, resp, body, http.StatusUnauthorized) // a sign-in's signature isn't this
	e.Clock.Advance(auth.LoginRetryDelay)
	resp, body = e.Web("POST", "/api/key", e.signedChallengeFor(auth.ProofKey, e.key))
	relaytest.Expect(t, resp, body, http.StatusOK)
	if got := relaytest.Decode[map[string]string](t, body)["wrappedKey"]; got != relaytest.WrappedKey {
		t.Fatalf("wrappedKey %q", got)
	}

	_, token := e.AddDevice("Phone")
	resp, body = e.Device(token, "POST", "/device/key", e.signedChallengeFor(auth.ProofKey, e.key))
	relaytest.Expect(t, resp, body, http.StatusOK)
	if got := relaytest.Decode[map[string]string](t, body)["wrappedKey"]; got != relaytest.WrappedKey {
		t.Fatalf("device wrappedKey %q", got)
	}
	_, other, _ := ed25519.GenerateKey(nil)
	resp, body = e.Device(token, "POST", "/device/key", e.signedChallengeFor(auth.ProofKey, other))
	relaytest.Expect(t, resp, body, http.StatusUnauthorized)
}

// Asking with the iv of the clip one has gets "unchanged", not the clip again.
func TestUnchangedClip(t *testing.T) {
	e := newEnv(t, 1024, nil)
	e.setUp()
	_, token := e.AddDevice("Phone")
	resp, body := e.Device(token, "PUT", "/clip", relaytest.ClipBody("sealed-bytes-from-laptop", 3))
	relaytest.Expect(t, resp, body, http.StatusNoContent)
	resp, body = e.Device(token, "GET", "/clip?peek=1", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	iv := relaytest.Decode[map[string]any](t, body)["iv"].(string)

	resp, body = e.Device(token, "GET", "/clip?have="+iv, nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if got := relaytest.Decode[map[string]any](t, body); got["unchanged"] != true || got["data"] != nil || got["expiresIn"] == nil {
		t.Fatalf("unchanged: %s", body)
	}
	resp, body = e.Device(token, "GET", "/clip?have=AAAAAAAAAAAAAAAA", nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if got := relaytest.Decode[map[string]any](t, body); got["data"] == nil {
		t.Fatalf("another iv: %s", body)
	}

	resp, body = e.signIn(e.key)
	relaytest.Expect(t, resp, body, http.StatusOK)
	resp, body = e.Web("GET", "/api/clip?have="+iv, nil)
	relaytest.Expect(t, resp, body, http.StatusOK)
	if got := relaytest.Decode[map[string]any](t, body); got["unchanged"] != true || got["clip"] != nil {
		t.Fatalf("web unchanged: %s", body)
	}
}
