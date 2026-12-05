// Command ccopy-cloud is Cross Copy Paste Cloud: the shared server
// (internal/relay) with accounts, plans and email, serving HTTPS with
// certificates from Let's Encrypt. It runs as a systemd service; see
// deploy/cloud.
//
// Configuration is entirely through CCOPY_* environment variables (config.go).
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"crosscopypaste/server/internal/db"
	"crosscopypaste/server/internal/mail"
	"crosscopypaste/server/internal/passkey"
	"crosscopypaste/server/internal/relay"
	"crosscopypaste/server/internal/settings"
	"crosscopypaste/server/internal/site"
)

const sourceURL = "https://github.com/DenocyteLab/CrossCopyPaste"

var version = "dev" // set with -ldflags "-X main.version=..."

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version", "-v":
			fmt.Println(version)
			return
		case "promo":
			if err := promo(os.Args[2:], os.Getenv, os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, "ccopy-cloud promo:", err)
				os.Exit(1)
			}
			return
		case "reset":
			if err := reset(os.Args[2:], os.Getenv, os.Stdin, os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, "ccopy-cloud reset:", err)
				os.Exit(1)
			}
			return
		case "settings":
			if err := settingsCmd(os.Args[2:], os.Getenv, os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, "ccopy-cloud settings:", err)
				os.Exit(1)
			}
			return
		case "suspend", "unsuspend", "bar", "unbar":
			if err := suspend(os.Args[1], os.Args[2:], os.Getenv, os.Stdout); err != nil {
				fmt.Fprintf(os.Stderr, "ccopy-cloud %s: %v\n", os.Args[1], err)
				os.Exit(1)
			}
			return
		default:
			fmt.Fprintln(os.Stderr, "usage: ccopy-cloud [version | promo | reset | settings | suspend | unsuspend | bar | unbar]  (configure with CCOPY_* environment variables; see deploy/cloud/ccopy-cloud.env.example)")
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
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}

	smtp := &fromSender{smtp: mail.SMTP{Addr: cfg.SMTPAddr, Username: cfg.SMTPUser, Password: cfg.SMTPPass, Site: cfg.Site}}
	smtp.from.Store(&cfg.MailFrom)
	var sender mail.Sender = smtp
	if cfg.SMTPAddr == "" {
		log.Printf("warning: no CCOPY_SMTP_ADDR, so emails (with their codes) are written to this log instead of sent: for trying it out only")
		sender = mail.Log{Logf: log.Printf}
	}
	var web *site.Site
	app, err := relay.New(relay.Options{
		Cloud:      true,
		Mail:       sender,
		DataDir:    cfg.DataDir,
		TTL:        cfg.TTL,
		ClipBudget: cfg.ClipBudget,
		Version:    version,
		Price:      cfg.Price,
		Contact:    cfg.Contact,
		Passkeys:   &passkey.RP{ID: cfg.PasskeyRPID, Name: "Cross Copy Paste", Origins: append(site.AndroidOrigins(), cfg.PasskeyOrigins...)},
		NotFound:   http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { web.ServeHTTP(w, r) }),
		Logf:       log.Printf,
	})
	if err != nil {
		return err
	}

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	var redirect http.Handler = http.HandlerFunc(redirectToHTTPS)
	var getCertificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	if cfg.TLSCert != "" {
		cert, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
		if err != nil {
			return err
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	} else {
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(cfg.Domains...),
			Cache:      autocert.DirCache(filepath.Join(cfg.DataDir, "acme")),
			Email:      cfg.ACMEEmail,
		}
		getCertificate = m.GetCertificate
		tlsConfig.GetCertificate = getCertificate
		tlsConfig.NextProtos = []string{"h2", "http/1.1", "acme-tls/1"} // TLS-ALPN-01 challenges on :443
		redirect = m.HTTPHandler(redirect)                              // and HTTP-01 on :80
	}

	web, err = site.New(site.Options{
		Plans: func() (free, premium site.Plan) {
			plan := func(name string) site.Plan {
				clip, devices, err := app.Plan(name)
				if err != nil {
					log.Printf("error: the %s plan: %v", name, err)
				}
				return site.Plan{ClipBytes: clip, Devices: devices}
			}
			return plan(db.PlanFree), plan(db.PlanPremium)
		},
		Price:     cfg.Price,
		SourceURL: sourceURL,
		Contact:   cfg.Contact,
		Operator:  cfg.Operator,
		TTL:       cfg.TTL,
		Logf:      log.Printf,
	})
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           onlyDomains(cfg.Domains, cfg.Site, routes(web, app.Handler())),
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	ln, err := net.Listen("tcp", cfg.HTTPSAddr)
	if err != nil {
		return err
	}
	errc := make(chan error, 2)
	go func() { errc <- srv.ServeTLS(ln, "", "") }()

	var plain *http.Server
	if cfg.HTTPAddr != "" {
		plain = &http.Server{Addr: cfg.HTTPAddr, Handler: redirect, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
		go func() { errc <- plain.ListenAndServe() }()
	}

	// Settings kept in the database win over the env file's, and can change
	// while it runs: it looks again every minute.
	settingsWatch := &watcher{
		stored: app.StoredSettings,
		getenv: os.Getenv,
		apply: func(v settings.Values) {
			app.SetLive(relay.Live{Price: v.Price, Contact: v.Contact, TTL: v.TTL, ClipBudget: v.ClipBudget, EmailOff: v.EmailOff})
			web.SetLive(site.Live{Price: v.Price, Contact: v.Contact, Operator: v.Operator, TTL: v.TTL})
			smtp.from.Store(&v.MailFrom)
		},
		logf: log.Printf,
	}
	settingsWatch.check()

	runCtx, stopRun := context.WithCancel(context.Background())
	go settingsWatch.run(runCtx, time.Minute)
	if getCertificate != nil {
		getCertificates(runCtx, cfg.Domains, getCertificate)
	}
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		app.Run(runCtx)
	}()

	log.Printf("Cross Copy Paste Cloud %s for %s, on %s", version, strings.Join(cfg.Domains, ", "), cfg.HTTPSAddr)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err = <-errc:
	case <-ctx.Done():
		log.Printf("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = srv.Shutdown(shutdownCtx)
		if plain != nil {
			plain.Shutdown(shutdownCtx)
		}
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

// routes sends the website's pages to the site, and everything else (the
// API and the web app) to the service.
func routes(web, app http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /{$}", web)
	for _, p := range site.Pages {
		if p != "/" {
			mux.Handle("GET "+p, web)
		}
	}
	mux.Handle("GET /site/", web)
	mux.Handle("GET /robots.txt", web)
	mux.Handle("GET /.well-known/assetlinks.json", web)
	mux.Handle("/", app)
	return mux
}

// redirectToHTTPS sends plain HTTP requests to the same address over HTTPS.
func redirectToHTTPS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "use HTTPS", http.StatusBadRequest)
		return
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusMovedPermanently)
}

// onlyDomains answers only to the configured names (and loopback, for
// checking it on the server itself), so the service can't be reached under
// someone else's name. The site's own name answers; the others (like www) send
// people to it. Browsers are told to always use HTTPS for them.
func onlyDomains(domains []string, site string, next http.Handler) http.Handler {
	main := domains[0]
	if u, err := url.Parse(site); err == nil && slices.Contains(domains, strings.ToLower(u.Hostname())) {
		main = strings.ToLower(u.Hostname())
	}
	loopback := []string{"localhost", "127.0.0.1", "::1"}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		host = strings.ToLower(strings.Trim(host, "[]"))
		switch {
		case slices.Contains(loopback, host): // not HSTS: it would hold for every other server on this computer
		case !slices.Contains(domains, host):
			http.Error(w, "unknown host", http.StatusMisdirectedRequest)
			return
		default:
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			if host != main {
				http.Redirect(w, r, strings.TrimSuffix(site, "/")+r.URL.RequestURI(), http.StatusPermanentRedirect)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// getCertificates gets each domain's certificate at the start, rather than
// when someone first visits (a browser might not wait, and warn). It also
// starts the renewals. Let's Encrypt limits failures, so it tries less and
// less often.
func getCertificates(ctx context.Context, domains []string, get func(*tls.ClientHelloInfo) (*tls.Certificate, error)) {
	for _, d := range domains {
		go func() {
			for _, wait := range []time.Duration{0, time.Minute, 10 * time.Minute, time.Hour, 6 * time.Hour} {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
				// As a current browser asks: for an ECDSA certificate.
				_, err := get(&tls.ClientHelloInfo{
					ServerName:       d,
					CipherSuites:     []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
					SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
					SupportedCurves:  []tls.CurveID{tls.CurveP256},
				})
				if err == nil {
					return
				}
				log.Printf("error: the certificate for %s: %v", d, err)
			}
		}()
	}
}
