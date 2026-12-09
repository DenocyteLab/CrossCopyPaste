package owner_test

import (
	"net/http"
	"testing"

	"crosscopypaste/server/internal/relaytest"
)

func TestNoPromoCodesWhenSelfHosted(t *testing.T) {
	e := newEnv(t, 1024, nil)
	resp, body := e.Web("POST", "/api/promo", map[string]string{"code": "CCOPY-2222-2222-2222"})
	relaytest.Expect(t, resp, body, http.StatusNotFound)
}

func TestNoPasskeysWhenSelfHosted(t *testing.T) {
	e := newEnv(t, 1024, nil)
	resp, body := e.Request(e.Plain, "POST", "/api/passkey/login/start", map[string]any{})
	relaytest.Expect(t, resp, body, http.StatusNotFound)
}
