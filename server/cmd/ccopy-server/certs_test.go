package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func mustPKI(t *testing.T, dir string, hosts []string, constrained bool, now time.Time) *PKI {
	t.Helper()
	p, err := ensurePKI(dir, hosts, constrained, now, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func verifyFor(p *PKI, host string, now time.Time) error {
	roots := x509.NewCertPool()
	roots.AddCert(p.CA)
	_, err := p.Leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: roots, CurrentTime: now})
	return err
}

func TestPKIGeneratedOnceAndReused(t *testing.T) {
	dir := t.TempDir()
	hosts := []string{"192.168.1.10", "tower.local"}
	p1 := mustPKI(t, dir, hosts, true, t0)

	for name, perm := range map[string]os.FileMode{caCertFile: 0o644, caKeyFile: 0o600, srvCertFile: 0o644, srvKeyFile: 0o600} {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != perm {
			t.Errorf("%s has mode %v, want %v", name, fi.Mode().Perm(), perm)
		}
	}

	p2 := mustPKI(t, dir, hosts, true, t0.Add(time.Hour))
	if p1.CA.SerialNumber.Cmp(p2.CA.SerialNumber) != 0 || p1.Leaf.SerialNumber.Cmp(p2.Leaf.SerialNumber) != 0 {
		t.Fatal("certificates were regenerated although nothing changed")
	}
	if p1.CAFingerprint != p2.CAFingerprint || len(p1.CAFingerprint) != 32*3-1 {
		t.Fatalf("fingerprint %q", p1.CAFingerprint)
	}
}

func TestLeafMeetsClientRequirements(t *testing.T) {
	p := mustPKI(t, t.TempDir(), []string{"192.168.1.10", "tower.local", "fd00::10"}, true, t0)
	for _, h := range []string{"192.168.1.10", "tower.local", "fd00::10", "localhost", "127.0.0.1"} {
		if err := verifyFor(p, h, t0); err != nil {
			t.Errorf("leaf does not verify for %s: %v", h, err)
		}
	}
	if err := verifyFor(p, "192.168.1.11", t0); err == nil {
		t.Error("leaf verified for a host it does not list")
	}
	// Apple's rules for certificates from custom CAs.
	if d := p.Leaf.NotAfter.Sub(p.Leaf.NotBefore); d > 825*24*time.Hour {
		t.Errorf("leaf validity %v exceeds 825 days", d)
	}
	if len(p.Leaf.ExtKeyUsage) != 1 || p.Leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("leaf EKU = %v", p.Leaf.ExtKeyUsage)
	}
	if chain := p.TLS.Certificate; len(chain) != 2 || !bytes.Equal(chain[0], p.Leaf.Raw) || !bytes.Equal(chain[1], p.CA.Raw) {
		t.Error("the server should send its certificate and then the CA's")
	}
	if !p.CA.IsCA || !p.CA.MaxPathLenZero {
		t.Error("CA should be a CA with path length 0")
	}
}

func TestRealTLSHandshake(t *testing.T) {
	p := mustPKI(t, t.TempDir(), []string{"tower.local"}, true, time.Now())
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{p.TLS}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.(*tls.Conn).Handshake()
			c.Close()
		}
	}()
	roots := x509.NewCertPool()
	roots.AddCert(p.CA)
	for _, name := range []string{"tower.local", "127.0.0.1"} {
		c, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: roots, ServerName: name})
		if err != nil {
			t.Fatalf("handshake as %s: %v", name, err)
		}
		c.Close()
	}
	if c, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{ServerName: "tower.local"}); err == nil {
		c.Close()
		t.Fatal("handshake succeeded without trusting the CA")
	}
}

func TestLeafReissuedWhenHostsChange(t *testing.T) {
	dir := t.TempDir()
	p1 := mustPKI(t, dir, []string{"tower.local"}, true, t0)
	p2 := mustPKI(t, dir, []string{"tower.local", "10.0.0.5"}, true, t0)
	if p1.CA.SerialNumber.Cmp(p2.CA.SerialNumber) != 0 {
		t.Fatal("CA must survive host changes")
	}
	if p1.Leaf.SerialNumber.Cmp(p2.Leaf.SerialNumber) == 0 {
		t.Fatal("leaf not reissued after host change")
	}
	if err := verifyFor(p2, "10.0.0.5", t0); err != nil {
		t.Fatal(err)
	}
}

func TestLeafRenewedBeforeExpiry(t *testing.T) {
	dir := t.TempDir()
	p1 := mustPKI(t, dir, []string{"tower.local"}, true, t0)
	later := p1.Leaf.NotAfter.Add(-leafRenewBefore + time.Hour)
	p2 := mustPKI(t, dir, []string{"tower.local"}, true, later)
	if p1.Leaf.SerialNumber.Cmp(p2.Leaf.SerialNumber) == 0 {
		t.Fatal("leaf not renewed near expiry")
	}
	if err := verifyFor(p2, "tower.local", later); err != nil {
		t.Fatal(err)
	}
}

func TestNameConstraintsProtectOtherSites(t *testing.T) {
	dir := t.TempDir()
	p := mustPKI(t, dir, []string{"tower.local"}, true, t0)
	_, caKey, err := loadOrCreateCA(dir, nil, true, t0, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	// Even someone holding the CA key can't mint a trusted cert for a public site.
	for _, h := range []string{"www.google.com", "8.8.8.8"} {
		evil, _, err := issueLeaf(p.CA, caKey, []string{h}, t0)
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		roots.AddCert(p.CA)
		if _, err := evil.Verify(x509.VerifyOptions{DNSName: h, Roots: roots, CurrentTime: t0}); err == nil {
			t.Errorf("constrained CA produced a valid certificate for %s", h)
		}
	}
	// Other LAN-style names still work without regenerating the CA.
	if _, err := ensurePKI(dir, []string{"nas.home.arpa", "192.168.1.20"}, true, t0, t.Logf); err != nil {
		t.Fatal(err)
	}
}

func TestPublicHostAddedLaterNeedsNewCA(t *testing.T) {
	dir := t.TempDir()
	mustPKI(t, dir, []string{"tower.local"}, true, t0)
	_, err := ensurePKI(dir, []string{"tower.local", "clip.example.com"}, true, t0, t.Logf)
	if err == nil || !strings.Contains(err.Error(), "not allowed by the existing CA") {
		t.Fatalf("expected a helpful name-constraint error, got %v", err)
	}
}

func TestPublicHostListedAtCreationIsAllowed(t *testing.T) {
	p := mustPKI(t, t.TempDir(), []string{"clip.example.com", "203.0.113.7"}, true, t0)
	for _, h := range []string{"clip.example.com", "203.0.113.7"} {
		if err := verifyFor(p, h, t0); err != nil {
			t.Errorf("%s: %v", h, err)
		}
	}
	if err := verifyFor(p, "other.example.com", t0); err == nil {
		t.Error("sibling public name should not be allowed")
	}
}

func TestUnconstrainedCA(t *testing.T) {
	dir := t.TempDir()
	p := mustPKI(t, dir, []string{"tower.local"}, false, t0)
	if len(p.CA.PermittedDNSDomains) != 0 || len(p.CA.PermittedIPRanges) != 0 {
		t.Fatal("CA should have no name constraints")
	}
	if _, err := ensurePKI(dir, []string{"clip.example.com"}, false, t0, t.Logf); err != nil {
		t.Fatal(err)
	}
}

func TestIncompleteCAIsAnError(t *testing.T) {
	dir := t.TempDir()
	mustPKI(t, dir, []string{"tower.local"}, true, t0)
	if err := os.Remove(filepath.Join(dir, caKeyFile)); err != nil {
		t.Fatal(err)
	}
	_, err := ensurePKI(dir, []string{"tower.local"}, true, t0, t.Logf)
	if err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("expected incomplete-CA error, got %v", err)
	}
}

func TestMismatchedKeyRejected(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	mustPKI(t, dirA, []string{"tower.local"}, true, t0)
	mustPKI(t, dirB, []string{"tower.local"}, true, t0)
	keyB, _ := os.ReadFile(filepath.Join(dirB, caKeyFile))
	os.WriteFile(filepath.Join(dirA, caKeyFile), keyB, 0o600)
	_, err := ensurePKI(dirA, []string{"tower.local"}, true, t0, t.Logf)
	if err == nil || !strings.Contains(err.Error(), "do not match") {
		t.Fatalf("expected key mismatch error, got %v", err)
	}
}

func TestSingleIPNet(t *testing.T) {
	if n := singleIPNet(net.ParseIP("203.0.113.7")); n.String() != "203.0.113.7/32" {
		t.Error(n)
	}
	if n := singleIPNet(net.ParseIP("2001:db8::1")); n.String() != "2001:db8::1/128" {
		t.Error(n)
	}
}

// A new CA vouches for web servers only: not for code or email.
func TestCAOnlyForWebServers(t *testing.T) {
	now := time.Now()
	ca, key, err := createCA([]string{"192.168.1.10"}, true, now)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for _, use := range []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning, x509.ExtKeyUsageEmailProtection, x509.ExtKeyUsageClientAuth} {
		der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
			SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "x"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
			ExtKeyUsage: []x509.ExtKeyUsage{use},
		}, ca, leafKey.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		leaf, _ := x509.ParseCertificate(der)
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{use}}); err == nil {
			t.Errorf("the CA vouches for %v", use)
		}
	}
}
