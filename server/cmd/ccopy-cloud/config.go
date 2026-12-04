package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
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

	TTL        time.Duration // CCOPY_TTL: how long a clip lives
	ClipBudget int64         // CCOPY_CLIP_BUDGET: bytes all waiting clips may take together

	Site     string // CCOPY_SITE: the address in emails' links, e.g. https://crosscopypaste.com
	MailFrom string // CCOPY_MAIL_FROM
	SMTPAddr string // CCOPY_SMTP_ADDR: e.g. email-smtp.eu-central-1.amazonaws.com:587; CCOPY_MAIL=log, for trying it out only, writes emails to the log instead
	SMTPUser string // CCOPY_SMTP_USERNAME
	SMTPPass string // CCOPY_SMTP_PASSWORD, or the file CCOPY_SMTP_PASSWORD_FILE names

	Price    string // CCOPY_PREMIUM_PRICE: what the website says Premium costs
	Contact  string // CCOPY_CONTACT: the website's contact address (optional)
	Operator string // CCOPY_OPERATOR: who runs the service, for the privacy policy and terms

	// PasskeyRPID (CCOPY_PASSKEY_RP_ID) is the domain passkeys belong to: the
	// first of CCOPY_DOMAINS unless set, and each of them must be it or under
	// it. PasskeyOrigins are the pages that may use them: https:// and each
	// domain (with the port, unless it's 443), plus any in
	// CCOPY_PASSKEY_ORIGINS (comma-separated, e.g. an Android app's
	// android:apk-key-hash:...).
	PasskeyRPID    string
	PasskeyOrigins []string
}

const (
	defaultTTL    = 10 * time.Minute
	defaultBudget = 512 << 20
)

func loadConfig(getenv func(string) string) (*Config, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	c := &Config{
		ACMEEmail:  get("CCOPY_ACME_EMAIL"),
		TLSCert:    get("CCOPY_TLS_CERT"),
		TLSKey:     get("CCOPY_TLS_KEY"),
		HTTPSAddr:  or(get("CCOPY_HTTPS_ADDR"), ":443"),
		HTTPAddr:   or(get("CCOPY_HTTP_ADDR"), ":80"),
		DataDir:    or(get("CCOPY_DATA_DIR"), "/var/lib/ccopy-cloud"),
		TTL:        defaultTTL,
		ClipBudget: defaultBudget,
		MailFrom:   or(get("CCOPY_MAIL_FROM"), "Cross Copy Paste <no-reply@crosscopypaste.com>"),
		SMTPAddr:   get("CCOPY_SMTP_ADDR"),
		SMTPUser:   get("CCOPY_SMTP_USERNAME"),
		SMTPPass:   getenv("CCOPY_SMTP_PASSWORD"),
		Price:      or(get("CCOPY_PREMIUM_PRICE"), "$4.99"),
		Contact:    get("CCOPY_CONTACT"),
		Operator:   get("CCOPY_OPERATOR"),
	}
	var errs []error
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
	if v := get("CCOPY_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second || d > defaultTTL { // the apps count on it, and the privacy policy says so
			errs = append(errs, fmt.Errorf("CCOPY_TTL=%q must be between 1s and 10m", v))
		} else {
			c.TTL = d
		}
	}
	if v := get("CCOPY_CLIP_BUDGET"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1<<20 {
			errs = append(errs, fmt.Errorf("CCOPY_CLIP_BUDGET=%q must be a number of bytes, at least 1048576", v))
		} else {
			c.ClipBudget = n
		}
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
