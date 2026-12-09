package main

// TLS material: a small local CA that each device trusts once, and a server
// certificate signed by it. Both are generated on first start and kept in the
// data directory. The server certificate is re-issued automatically when it
// nears expiry or CCOPY_HOSTS changes; the CA stays, so devices keep trusting it.

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	caCertFile  = "ca.crt"
	caKeyFile   = "ca.key"
	srvCertFile = "server.crt"
	srvKeyFile  = "server.key"

	caValidity      = 10 * 365 * 24 * time.Hour
	leafValidity    = 800 * 24 * time.Hour // Apple requires <= 825 days for certs from custom CAs
	leafRenewBefore = 30 * 24 * time.Hour
)

// Names and addresses a name-constrained CA may vouch for. Public names and
// IPs are excluded, so a leaked CA key can't be used to impersonate other
// websites to devices that trust it.
var (
	localDNSDomains = []string{"local", "lan", "home.arpa", "internal", "localhost"}
	localIPRanges   = []string{
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", // RFC 1918
		"127.0.0.0/8", "169.254.0.0/16", "100.64.0.0/10", // loopback, link-local, CGNAT/Tailscale
		"::1/128", "fc00::/7", "fe80::/10",
	}
)

type PKI struct {
	CA            *x509.Certificate
	CAFingerprint string // SHA-256 of the CA certificate, colon-separated hex
	TLS           tls.Certificate
	Leaf          *x509.Certificate
}

func ensurePKI(dir string, hosts []string, constrained bool, now time.Time, logf func(string, ...any)) (*PKI, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("cannot create data directory %s: %w", dir, err)
	}
	ca, caKey, err := loadOrCreateCA(dir, hosts, constrained, now, logf)
	if err != nil {
		return nil, err
	}
	tlsCert, leaf, err := loadOrCreateLeaf(dir, ca, caKey, hosts, now, logf)
	if err != nil {
		return nil, err
	}
	return &PKI{CA: ca, CAFingerprint: fingerprint(ca), TLS: tlsCert, Leaf: leaf}, nil
}

func loadOrCreateCA(dir string, hosts []string, constrained bool, now time.Time, logf func(string, ...any)) (*x509.Certificate, crypto.Signer, error) {
	certPath, keyPath := filepath.Join(dir, caCertFile), filepath.Join(dir, caKeyFile)
	certPEM, certErr := os.ReadFile(certPath)
	keyPEM, keyErr := os.ReadFile(keyPath)

	switch {
	case certErr == nil && keyErr == nil:
		cert, key, err := parseCertAndKey(certPEM, keyPEM)
		if err != nil {
			return nil, nil, fmt.Errorf("existing CA in %s is unusable: %w (delete %s and %s to generate a new one, then reinstall it on your devices)", dir, err, caCertFile, caKeyFile)
		}
		if !cert.IsCA {
			return nil, nil, fmt.Errorf("%s is not a CA certificate", certPath)
		}
		if now.After(cert.NotAfter) {
			return nil, nil, fmt.Errorf("the CA in %s expired on %s: delete %s and %s to generate a new one, then reinstall it on your devices", dir, cert.NotAfter.Format(time.DateOnly), caCertFile, caKeyFile)
		}
		return cert, key, nil

	case errors.Is(certErr, fs.ErrNotExist) && errors.Is(keyErr, fs.ErrNotExist):
		cert, key, err := createCA(hosts, constrained, now)
		if err != nil {
			return nil, nil, err
		}
		if err := writeKeyPair(certPath, keyPath, cert, key); err != nil {
			return nil, nil, err
		}
		logf("generated a new local CA; install %s on your devices (SHA-256 %s)", certPath, fingerprint(cert))
		return cert, key, nil

	default:
		return nil, nil, fmt.Errorf("CA files in %s are incomplete or unreadable (%s: %v, %s: %v): restore them, or delete both to generate a new CA and reinstall it on your devices",
			dir, caCertFile, errOrOK(certErr), caKeyFile, errOrOK(keyErr))
	}
}

func createCA(hosts []string, constrained bool, now time.Time) (*x509.Certificate, crypto.Signer, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          randomSerial(),
		Subject:               pkix.Name{CommonName: "CrossCopyPaste Local CA " + now.UTC().Format(time.DateOnly), Organization: []string{"CrossCopyPaste"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(caValidity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		// For web servers only: whoever got ca.key couldn't sign email or code
		// that a device trusting this CA would accept.
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if constrained {
		applyNameConstraints(tmpl, hosts)
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return nil, nil, fmt.Errorf("creating CA certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	return cert, key, err
}

func applyNameConstraints(t *x509.Certificate, hosts []string) {
	t.PermittedDNSDomainsCritical = true
	t.PermittedDNSDomains = slices.Clone(localDNSDomains)
	for _, cidr := range localIPRanges {
		_, n, _ := net.ParseCIDR(cidr)
		t.PermittedIPRanges = append(t.PermittedIPRanges, n)
	}
	// Hosts the user explicitly listed are always allowed, even if public.
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			if !slices.ContainsFunc(t.PermittedIPRanges, func(n *net.IPNet) bool { return n.Contains(ip) }) {
				t.PermittedIPRanges = append(t.PermittedIPRanges, singleIPNet(ip))
			}
		} else if !slices.ContainsFunc(t.PermittedDNSDomains, func(d string) bool { return h == d || strings.HasSuffix(h, "."+d) }) {
			t.PermittedDNSDomains = append(t.PermittedDNSDomains, h)
		}
	}
}

func singleIPNet(ip net.IP) *net.IPNet {
	if v4 := ip.To4(); v4 != nil {
		return &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)}
	}
	return &net.IPNet{IP: ip.To16(), Mask: net.CIDRMask(128, 128)}
}

// certHosts is what the server certificate covers: the configured hosts plus
// loopback names for the container's own health check.
func certHosts(hosts []string) []string {
	out := slices.Clone(hosts)
	for _, h := range []string{"localhost", "127.0.0.1"} {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

func loadOrCreateLeaf(dir string, ca *x509.Certificate, caKey crypto.Signer, hosts []string, now time.Time, logf func(string, ...any)) (tls.Certificate, *x509.Certificate, error) {
	certPath, keyPath := filepath.Join(dir, srvCertFile), filepath.Join(dir, srvKeyFile)
	want := certHosts(hosts)

	reason := "none found"
	if certPEM, err := os.ReadFile(certPath); err == nil {
		if keyPEM, err := os.ReadFile(keyPath); err == nil {
			if cert, key, err := parseCertAndKey(certPEM, keyPEM); err == nil {
				if reason = leafProblem(cert, ca, want, now); reason == "" {
					return serverCert(cert, ca, key), cert, nil
				}
			} else {
				reason = "existing one is unreadable"
			}
		}
	}

	cert, key, err := issueLeaf(ca, caKey, want, now)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	if p := leafProblem(cert, ca, want, now); p != "" {
		return tls.Certificate{}, nil, fmt.Errorf("cannot issue a server certificate: %s", p)
	}
	if err := writeKeyPair(certPath, keyPath, cert, key); err != nil {
		return tls.Certificate{}, nil, err
	}
	logf("issued a new server certificate for %s (%s), valid until %s", strings.Join(want, ", "), reason, cert.NotAfter.Format(time.DateOnly))
	return serverCert(cert, ca, key), cert, nil
}

// serverCert sends the CA along with the server's certificate: the Android app
// finds it there, by the fingerprint in its setup code.
func serverCert(cert, ca *x509.Certificate, key crypto.Signer) tls.Certificate {
	return tls.Certificate{Certificate: [][]byte{cert.Raw, ca.Raw}, PrivateKey: key, Leaf: cert}
}

func issueLeaf(ca *x509.Certificate, caKey crypto.Signer, hosts []string, now time.Time) (*x509.Certificate, crypto.Signer, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: randomSerial(),
		Subject:      pkix.Name{CommonName: hosts[0], Organization: []string{"CrossCopyPaste"}},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(leafValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, key.Public(), caKey)
	if err != nil {
		return nil, nil, fmt.Errorf("creating server certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	return cert, key, err
}

// leafProblem returns why cert can't be used for hosts, or "" if it can.
func leafProblem(cert, ca *x509.Certificate, hosts []string, now time.Time) string {
	if err := cert.CheckSignatureFrom(ca); err != nil {
		return "not signed by the current CA"
	}
	if now.Before(cert.NotBefore) {
		return "not valid yet"
	}
	if now.Add(leafRenewBefore).After(cert.NotAfter) {
		return "expiring soon"
	}
	have := slices.Clone(cert.DNSNames)
	for _, ip := range cert.IPAddresses {
		have = append(have, ip.String())
	}
	slices.Sort(have)
	if !slices.Equal(have, slices.Sorted(slices.Values(hosts))) {
		return "host list changed"
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	for _, h := range hosts {
		opts := x509.VerifyOptions{DNSName: h, Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		if _, err := cert.Verify(opts); err != nil {
			return fmt.Sprintf("%q is not allowed by the existing CA (%v); if you added a new host, delete %s and %s to generate a new CA, then reinstall it on your devices", h, err, caCertFile, caKeyFile)
		}
	}
	return ""
}

func parseCertAndKey(certPEM, keyPEM []byte) (*x509.Certificate, crypto.Signer, error) {
	cb, _ := pem.Decode(certPEM)
	if cb == nil || cb.Type != "CERTIFICATE" {
		return nil, nil, errors.New("no PEM certificate found")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	kb, _ := pem.Decode(keyPEM)
	if kb == nil || kb.Type != "PRIVATE KEY" {
		return nil, nil, errors.New("no PEM private key found")
	}
	k, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, ok := k.(crypto.Signer)
	if !ok {
		return nil, nil, errors.New("unsupported private key type")
	}
	if pub, ok := cert.PublicKey.(interface{ Equal(crypto.PublicKey) bool }); !ok || !pub.Equal(key.Public()) {
		return nil, nil, errors.New("certificate and private key do not match")
	}
	return cert, key, nil
}

func writeKeyPair(certPath, keyPath string, cert *x509.Certificate, key crypto.Signer) error {
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return err
	}
	return writeFileAtomic(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0o644)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("cannot write to %s (is it writable by uid %d?): %w", filepath.Dir(path), os.Getuid(), err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

func randomSerial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err)
	}
	return n.Add(n, big.NewInt(1)) // never zero
}

func errOrOK(err error) string {
	if err == nil {
		return "ok"
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "missing"
	}
	return err.Error()
}
