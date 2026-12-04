package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"crosscopypaste/server/internal/settings"
)

// Config is ccopy-cloud's configuration, from CCOPY_* environment variables
// (the main ones are in deploy/cloud/ccopy-cloud.env.example).
type Config struct {
	Domains   []string // CCOPY_DOMAINS: the names it answers to, e.g. crosscopypaste.com; certificates come from Let's Encrypt for these
	ACMEEmail string   // CCOPY_ACME_EMAIL: Let's Encrypt's notices go here (optional)
	TLSCert   string   // CCOPY_TLS_CERT and CCOPY_TLS_KEY: certificate files to use instead of Let's Encrypt
	TLSKey    string
	HTTPSAddr string // CCOPY_HTTPS_ADDR: where to listen for HTTPS (:443)
	HTTPAddr  string // CCOPY_HTTP_ADDR: where to listen for plain HTTP, which only redirects (:80; "off" for none)
	DataDir   string // CCOPY_DATA_DIR: the database and certificates

	// The settings that can also be kept in the database, and change while
	// it runs (internal/settings): price, operator, contact, mail sender, clip
	// time and memory, and which emails go out. Here: the env file's values,
	// or the defaults.
	settings.Values

	Site     string // CCOPY_SITE: the address in emails' links, e.g. https://crosscopypaste.com
	SMTPAddr string // CCOPY_SMTP_ADDR: e.g. email-smtp.eu-central-1.amazonaws.com:587; CCOPY_MAIL=log, for trying it out only, writes emails to the log instead
	SMTPUser string // CCOPY_SMTP_USERNAME
	SMTPPass string // CCOPY_SMTP_PASSWORD, or the file CCOPY_SMTP_PASSWORD_FILE names

	// PasskeyRPID (CCOPY_PASSKEY_RP_ID) is the domain passkeys belong to: the
	// first of CCOPY_DOMAINS unless set, and each of them must be it or under
	// it. PasskeyOrigins are the pages that may use them: https:// and each
	// domain (with the port, unless it's 443), plus any in
	// CCOPY_PASSKEY_ORIGINS (comma-separated, e.g. an Android app's
	// android:apk-key-hash:...).
	PasskeyRPID    string
	PasskeyOrigins []string
}

func loadConfig(getenv func(string) string) (*Config, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	var errs []error
	c := &Config{
		ACMEEmail: get("CCOPY_ACME_EMAIL"),
		TLSCert:   get("CCOPY_TLS_CERT"),
		TLSKey:    get("CCOPY_TLS_KEY"),
		HTTPSAddr: or(get("CCOPY_HTTPS_ADDR"), ":443"),
		HTTPAddr:  or(get("CCOPY_HTTP_ADDR"), ":80"),
		DataDir:   or(get("CCOPY_DATA_DIR"), "/var/lib/ccopy-cloud"),
		SMTPAddr:  get("CCOPY_SMTP_ADDR"),
		SMTPUser:  get("CCOPY_SMTP_USERNAME"),
		SMTPPass:  getenv("CCOPY_SMTP_PASSWORD"),
	}
	c.Values, errs = settings.Resolve(nil, getenv)
	for _, d := range strings.Split(get("CCOPY_DOMAINS"), ",") {
		if d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), "."); d != "" {
			c.Domains = append(c.Domains, d)
		}
	}
	if len(c.Domains) == 0 {
		errs = append(errs, errors.New("CCOPY_DOMAINS is needed: the names this server answers to, e.g. crosscopypaste.com"))
	} else {
		c.Site = or(get("CCOPY_SITE"), "https://"+c.Domains[0])
	}
	if len(c.Domains) > 0 {
		c.PasskeyRPID = strings.ToLower(or(get("CCOPY_PASSKEY_RP_ID"), c.Domains[0]))
		port := ""
		if _, p, err := net.SplitHostPort(c.HTTPSAddr); err == nil && p != "443" {
			port = ":" + p
		}
		for _, d := range c.Domains {
			if d != c.PasskeyRPID && !strings.HasSuffix(d, "."+c.PasskeyRPID) {
				errs = append(errs, fmt.Errorf("CCOPY_PASSKEY_RP_ID=%q must be each of CCOPY_DOMAINS, or a domain they're under (%q isn't)", c.PasskeyRPID, d))
				continue
			}
			c.PasskeyOrigins = append(c.PasskeyOrigins, "https://"+d+port)
		}
		for _, o := range strings.Split(get("CCOPY_PASSKEY_ORIGINS"), ",") {
			if o = strings.TrimSpace(o); o != "" {
				c.PasskeyOrigins = append(c.PasskeyOrigins, o)
			}
		}
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		errs = append(errs, errors.New("CCOPY_TLS_CERT and CCOPY_TLS_KEY go together"))
	}
	if strings.EqualFold(c.HTTPAddr, "off") {
		c.HTTPAddr = ""
	}
	if f := get("CCOPY_SMTP_PASSWORD_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			errs = append(errs, fmt.Errorf("CCOPY_SMTP_PASSWORD_FILE: %w", err))
		}
		c.SMTPPass = strings.TrimSpace(string(b))
	}
	if c.SMTPAddr == "" && get("CCOPY_MAIL") != "log" {
		errs = append(errs, errors.New("CCOPY_SMTP_ADDR is needed, to send email (or CCOPY_MAIL=log, for trying it out, to write emails and their codes to the log)"))
	}
	if c.SMTPAddr != "" && (c.SMTPUser == "" || c.SMTPPass == "") {
		errs = append(errs, errors.New("CCOPY_SMTP_ADDR needs CCOPY_SMTP_USERNAME and CCOPY_SMTP_PASSWORD (or CCOPY_SMTP_PASSWORD_FILE)"))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return c, nil
}

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
