package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Problem reports: an outage (two or more tries in a row that couldn't
// reach the server) is reported once it's back, a single failed try isn't,
// and nothing is sent when the account has reports off.
func TestReportsProblems(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]string
	reportsOn := true
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/device":
			json.NewEncoder(w).Encode(map[string]any{"id": "d1", "name": "box", "reports": reportsOn})
		case "/device/report":
			var b map[string]string
			json.NewDecoder(r.Body).Decode(&b)
			got = append(got, b)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	mark := filepath.Join(t.TempDir(), "config-offline")

	// Nothing listens on port 1: the server can't be reached.
	down := &client{base: "https://127.0.0.1:1", host: "127.0.0.1:1", token: "t", http: &http.Client{Timeout: 2 * time.Second}, offlineMark: mark}
	if _, err := down.call(http.MethodGet, "/clip", nil); err == nil {
		t.Fatal("reached a server that isn't there")
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("not marked offline: %v", err)
	}

	up := &client{base: srv.URL, host: strings.TrimPrefix(srv.URL, "https://"), token: "t", http: srv.Client(), offlineMark: mark}

	// One try that failed: a blip, not reported.
	if _, err := up.call(http.MethodGet, "/clip", nil); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("a blip was reported: %v", got)
	}

	// Two tries in a row: an outage.
	down.call(http.MethodGet, "/clip", nil)
	down.call(http.MethodGet, "/clip", nil)
	if s, _ := readSpell(mark); s.Count != 2 {
		t.Fatalf("spell: %+v", s)
	}
	if _, err := up.call(http.MethodGet, "/clip", nil); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0]["kind"] != "offline" || got[0]["os"] == "" {
		t.Fatalf("reports: %v", got)
	}
	if _, err := os.Stat(mark); !os.IsNotExist(err) {
		t.Fatalf("still marked offline: %v", err)
	}
	// Reported once.
	up.call(http.MethodGet, "/clip", nil)
	if len(got) != 1 {
		t.Fatalf("reports: %v", got)
	}

	// The account turned reports off: nothing goes.
	reportsOn = false
	up.report("decrypt-failed")
	if len(got) != 1 {
		t.Fatalf("sent with reports off: %v", got)
	}
	reportsOn = true
	up.report("decrypt-failed")
	if len(got) != 2 || got[1]["kind"] != "decrypt-failed" {
		t.Fatalf("reports: %v", got)
	}
}
