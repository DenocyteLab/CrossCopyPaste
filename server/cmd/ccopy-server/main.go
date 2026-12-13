// Command ccopy-server is self-hosted Cross Copy Paste: a tiny HTTPS service
// that holds one end-to-end encrypted piece of text in memory so your devices
// can pass it around, plus the web UI to manage them. The server itself is
// internal/relay; this program adds what self-hosting needs: its own
// certificates, dropping root, and a health check for Docker.
//
// Configuration is entirely through CCOPY_* environment variables; see config.go
// and the README.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"crosscopypaste/server/internal/owner"
	"crosscopypaste/server/internal/relay"
	"crosscopypaste/server/internal/store"
)

var version = "dev" // set with -ldflags "-X main.version=..."

// apps are the apps this release has ("windows,macos,android,cli"), for their
// update notices; set with -ldflags "-X main.apps=..." ("" for all).
var apps = ""

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			os.Exit(healthcheck())
		case "version", "--version", "-v":
			fmt.Println(version)
			return
		default:
			fmt.Fprintln(os.Stderr, "usage: ccopy-server [healthcheck | version]  (configure with CCOPY_* environment variables)")
			os.Exit(2)
		}
	}
	if err := run(); err != nil {
		log.Printf("error: %v", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	if err := dropPrivileges(cfg.DataDir, os.Getenv); err != nil {
		return err
	}
	fitMemory(os.Getenv("GOMEMLIMIT"), os.ReadFile)
	pki, err := ensurePKI(cfg.DataDir, cfg.Hosts, cfg.CAConstrained, time.Now(), log.Printf)
	if err != nil {
		return err
	}
	database, err := store.Open(filepath.Join(cfg.DataDir, store.FileName), nil)
	if err != nil {
		return err
	}
	owned := owner.New(owner.Options{MaxBytes: cfg.MaxBytes, MaxDevices: cfg.MaxDevices})
	app, err := relay.New(relay.Options{
		Store:      database,
		Accounts:   owned,
		MinApps:    cfg.MinApps,
		TTL:        cfg.TTL,
		CAPEM:      pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pki.CA.Raw}),
		LocalHosts: certHosts(cfg.Hosts),
		Version:    version,
		Apps:       apps,
		Logf:       log.Printf,
	})
	if err != nil {
		database.Close()
		return err
	}
	srv := &http.Server{
		Handler: app.Handler(),
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{pki.TLS},
		},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		return err
	}

	local := fmt.Sprintf("https://%s:%d", urlHost(cfg.Hosts[0]), cfg.Port)
	log.Printf("CrossCopyPaste %s listening on port %d", version, cfg.Port)
	log.Printf("clips are end-to-end encrypted and kept in memory only; they expire after %s; max size %d bytes", cfg.TTL, cfg.MaxBytes)
	if !app.HasWebUI() {
		log.Printf("warning: this build has no web UI")
	}
	if cfg.HostsSet {
		log.Printf("for devices on your network: %s (CA certificate %s, SHA-256 %s)", local, filepath.Join(cfg.DataDir, caCertFile), pki.CAFingerprint)
	}
	owned.Announce(local)

	errc := make(chan error, 1)
	go func() { errc <- srv.ServeTLS(ln, "", "") }()
	runCtx, stopRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		app.Run(runCtx)
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err = <-errc:
	case <-ctx.Done():
		log.Printf("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = srv.Shutdown(shutdownCtx)
	}
	stopRun()
	<-runDone
	if cerr := app.Close(); cerr != nil {
		log.Printf("error: %v", cerr)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// healthcheck is run by Docker's HEALTHCHECK inside the container.
func healthcheck() int {
	if err := becomeOwner(os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	port := envOr("CCOPY_PORT", fmt.Sprint(defaultPort))
	caPEM, err := os.ReadFile(filepath.Join(envOr("CCOPY_DATA_DIR", defaultDataDir), caCertFile))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(caPEM)
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}},
	}
	resp, err := client.Get("https://127.0.0.1:" + port + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "unexpected status:", resp.Status)
		return 1
	}
	return 0
}

// urlHost brackets IPv6 addresses for use in a URL.
func urlHost(h string) string {
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
