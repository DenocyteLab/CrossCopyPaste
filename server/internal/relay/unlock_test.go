package relay

import (
	"bytes"
	"net/http"
	"testing"
	"time"
)

func unlockingPhone(t *testing.T, e *cloudEnv, p *person, name string) string {
	t.Helper()
	resp, body := e.deviceSignIn(p, name)
	expect(t, resp, body, http.StatusCreated)
	return decode[map[string]any](t, body)["token"].(string)
}

// A phone unlocks a browser on its own account: once, for five minutes, and
// nobody else's.
func TestUnlockWithAPhone(t *testing.T) {
	e := newCloudEnv(t)
	ana := e.signUp("ana@example.com")
	phone := unlockingPhone(t, e, ana, "Pixel")
	key := map[string]string{"publicKey": b64url(append([]byte{4}, bytes.Repeat([]byte{1}, 64)...)), "wrappedKey": b64url(bytes.Repeat([]byte{2}, wrappedKeySize))}
	start := func() string {
		t.Helper()
		resp, body := e.web("POST", "/api/unlock", map[string]any{})
		expect(t, resp, body, http.StatusCreated)
		got := decode[map[string]any](t, body)
		if got["expiresIn"] != 300.0 || len(got["id"].(string)) != 22 {
			t.Fatalf("%v", got)
		}
		return got["id"].(string)
	}

	id := start()
	resp, body := e.web("GET", "/api/unlock/"+id, nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(phone, "GET", "/device/unlock/"+id, nil)
	expect(t, resp, body, http.StatusOK)
	if got := decode[map[string]any](t, body); got["browser"] != "A browser" || got["age"] != 0.0 {
		t.Fatalf("%v", got)
	}
	for _, bad := range []map[string]string{
		{"publicKey": key["publicKey"]}, {"wrappedKey": key["wrappedKey"]},
		{"publicKey": b64url(bytes.Repeat([]byte{1}, 65)), "wrappedKey": key["wrappedKey"]},
		{"publicKey": key["publicKey"], "wrappedKey": "AAAA"},
	} {
		resp, body = e.device(phone, "POST", "/device/unlock/"+id, bad)
		expect(t, resp, body, http.StatusBadRequest)
	}
	resp, body = e.device(phone, "POST", "/device/unlock/"+id, key)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(phone, "POST", "/device/unlock/"+id, key) // a second answer can't replace the first
	expect(t, resp, body, http.StatusNotFound)
	resp, body = e.web("GET", "/api/unlock/"+id, nil)
	expect(t, resp, body, http.StatusOK)
	if got := decode[map[string]string](t, body); got["publicKey"] != key["publicKey"] || got["wrappedKey"] != key["wrappedKey"] {
		t.Fatalf("%v", got)
	}
	resp, body = e.web("GET", "/api/unlock/"+id, nil) // once
	expect(t, resp, body, http.StatusNotFound)

	// Refused, cancelled, and expired.
	id = start()
	resp, body = e.device(phone, "DELETE", "/device/unlock/"+id, nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(phone, "POST", "/device/unlock/"+id, key)
	expect(t, resp, body, http.StatusNotFound)
	resp, body = e.web("GET", "/api/unlock/"+id, nil)
	expect(t, resp, body, http.StatusGone)
	id = start()
	resp, body = e.web("DELETE", "/api/unlock/"+id, nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = e.device(phone, "GET", "/device/unlock/"+id, nil)
	expect(t, resp, body, http.StatusNotFound)

	// Without signing in, nothing; and another account's device can't see it.
	id = start()
	resp, body = e.request(e.plain, "GET", "/api/unlock/"+id, nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.request(e.plain, "POST", "/api/unlock", map[string]any{})
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = e.request(e.plain, "GET", "/device/unlock/"+id, nil)
	expect(t, resp, body, http.StatusUnauthorized)
	eve := e.signUp("eve@example.com")
	evil := unlockingPhone(t, e, eve, "Evil phone")
	for _, method := range []string{"GET", "POST"} {
		resp, body = e.device(evil, method, "/device/unlock/"+id, key)
		expect(t, resp, body, http.StatusNotFound)
	}
	e.device(evil, "DELETE", "/device/unlock/"+id, nil)
	resp, body = e.device(phone, "POST", "/device/unlock/"+id, key) // eve's refusal changed nothing
	expect(t, resp, body, http.StatusNoContent)
}

func TestUnlocksExpireAndAreLimited(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	u := newUnlocks(func() time.Time { return now })
	ids := []string{}
	for range maxUnlocks + 1 {
		ids = append(ids, u.add("ana", "Chrome on Windows"))
		now = now.Add(time.Second)
	}
	has := func(id string) bool { return u.with(id, "ana", func(*unlockRequest) {}) }
	if has(ids[0]) || !has(ids[1]) || !has(ids[maxUnlocks]) {
		t.Fatal("the oldest should make room")
	}
	if u.with(ids[1], "eve", func(*unlockRequest) {}) {
		t.Fatal("another account's")
	}
	now = now.Add(unlockTTL)
	if has(ids[maxUnlocks]) {
		t.Fatal("expired")
	}
	u.add("bob", "")
	if len(u.m) != 1 {
		t.Fatalf("%d kept", len(u.m))
	}
}
