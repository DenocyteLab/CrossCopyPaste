// Package settings is the Cloud's settings that can change while it runs.
// Each can be kept in the database, by the same name as in the env file (like
// CCOPY_PREMIUM_PRICE). A value in the database wins; without one, the env
// file's is used, or the default. Every value is checked first, so a bad one
// is never used.
package settings

import (
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode"

	mailer "crosscopypaste/server/internal/mail"
)

// Values is what the settings are, all checked.
type Values struct {
	Price      string        // CCOPY_PREMIUM_PRICE: what Premium costs once, like "$4.99"
	Operator   string        // CCOPY_OPERATOR: who runs the service, for the privacy policy and terms
	Contact    string        // CCOPY_CONTACT: the address for questions ("" for none)
	MailFrom   string        // CCOPY_MAIL_FROM: who emails come from
	TTL        time.Duration // CCOPY_TTL: how long a clip waits
	ClipBudget int64         // CCOPY_CLIP_BUDGET: bytes all waiting clips may take together
	// EmailOff are the emails not to send (CCOPY_EMAIL_*=off). Codes and
	// links people ask for can't be turned off.
	EmailOff map[mailer.Kind]bool
}

// Defaults are the values without any setting.
func Defaults() Values {
	return Values{
		Price:      "$4.99",
		MailFrom:   "Cross Copy Paste <no-reply@crosscopypaste.com>",
		TTL:        DefaultTTL,
		ClipBudget: 512 << 20,
		EmailOff:   map[mailer.Kind]bool{},
	}
}

// DefaultTTL is how long a clip waits unless a setting says otherwise.
const DefaultTTL = 10 * time.Minute

// MaxTTL is the longest a clip may wait: the apps refuse clips older than a
// day (and a little, for clocks that are off). The website and the privacy
// policy say the wait time that's set.
const MaxTTL = 24 * time.Hour

// Setting is one setting.
type Setting struct {
	Name  string // as in the env file
	About string // what it is
	// set checks a value and, if it's right, puts it in v.
	set func(v *Values, value string) error
}

// Emails are the emails that can be turned off, by setting.
var Emails = map[string]mailer.Kind{
	"CCOPY_EMAIL_SIGN_IN":  mailer.SignIn,
	"CCOPY_EMAIL_PASSWORD": mailer.Changed,
	"CCOPY_EMAIL_PASSKEY":  mailer.Passkey,
	"CCOPY_EMAIL_DELETED":  mailer.Deleted,
	"CCOPY_EMAIL_EXISTS":   mailer.Exists,
	"CCOPY_EMAIL_BARRED":   mailer.Barred,
	"CCOPY_EMAIL_ADDRESS":  mailer.EmailChanged,
}

// All is every setting, in the order they're listed.
var All = []Setting{
	{"CCOPY_PREMIUM_PRICE", "what Premium costs once, like $4.99", func(v *Values, s string) error {
		if s == "" || len([]rune(s)) > 20 || !strings.ContainsFunc(s, unicode.IsDigit) || !printable(s) {
			return errors.New("a price, like $4.99")
		}
		v.Price = s
		return nil
	}},
	{"CCOPY_OPERATOR", "who runs the service, like Jane Doe, USA (privacy policy and terms)", func(v *Values, s string) error {
		if len([]rune(s)) > 200 || !printable(s) {
			return errors.New("a name and country, on one line")
		}
		v.Operator = s
		return nil
	}},
	{"CCOPY_CONTACT", "the address for questions, like support@example.com (empty: none)", func(v *Values, s string) error {
		s = strings.ToLower(s)
		if s != "" {
			a, err := mail.ParseAddress(s)
			if err != nil || a.Name != "" || a.Address != s || !strings.Contains(s[strings.LastIndex(s, "@"):], ".") {
				return errors.New("an email address, like support@example.com")
			}
		}
		v.Contact = s
		return nil
	}},
	{"CCOPY_MAIL_FROM", "who emails come from, like Cross Copy Paste <no-reply@example.com>", func(v *Values, s string) error {
		if _, err := mail.ParseAddress(s); err != nil {
			return errors.New("a name and address, like Cross Copy Paste <no-reply@example.com>")
		}
		v.MailFrom = s
		return nil
	}},
	{"CCOPY_TTL", "how long a clip waits for another device, from 1s to 24h, like 10m", func(v *Values, s string) error {
		d, err := time.ParseDuration(s)
		if err != nil || d < time.Second || d > MaxTTL {
			return errors.New("a time from 1s to 24h, like 10m")
		}
		v.TTL = d
		return nil
	}},
	{"CCOPY_CLIP_BUDGET", "bytes all waiting clips may take together, at least 1048576", func(v *Values, s string) error {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 1<<20 {
			return errors.New("a number of bytes, at least 1048576")
		}
		v.ClipBudget = n
		return nil
	}},
	emailSetting("CCOPY_EMAIL_SIGN_IN", "on or off: the email about each new sign-in"),
	emailSetting("CCOPY_EMAIL_PASSWORD", "on or off: the email when the password is changed or reset"),
	emailSetting("CCOPY_EMAIL_PASSKEY", "on or off: the email when a passkey is added"),
	emailSetting("CCOPY_EMAIL_DELETED", "on or off: the email when an account is deleted"),
	emailSetting("CCOPY_EMAIL_EXISTS", "on or off: the email when someone signs up with an address that has an account"),
	emailSetting("CCOPY_EMAIL_BARRED", "on or off: the email when someone signs up with a barred address"),
	emailSetting("CCOPY_EMAIL_ADDRESS", "on or off: the email to the old address when an account's address changes"),
}

func emailSetting(name, about string) Setting {
	return Setting{name, about, func(v *Values, s string) error {
		switch strings.ToLower(s) {
		case "on":
			delete(v.EmailOff, Emails[name])
		case "off":
			v.EmailOff[Emails[name]] = true
		default:
			return errors.New("on or off")
		}
		return nil
	}}
}

// Find returns a setting by name.
func Find(name string) (Setting, bool) {
	for _, s := range All {
		if s.Name == name {
			return s, true
		}
	}
	return Setting{}, false
}

// Check says whether a value is right for a setting.
func Check(name, value string) error {
	s, ok := Find(name)
	if !ok {
		return fmt.Errorf("there's no setting called %s", name)
	}
	v := Defaults()
	if err := s.set(&v, strings.TrimSpace(value)); err != nil {
		return fmt.Errorf("%s must be %w", name, err)
	}
	return nil
}

// Resolve works out every setting: from stored (the database) if it has a
// right value, else from the environment, else the default. It returns what
// was wrong with the values it couldn't use, which it skipped.
func Resolve(stored map[string]string, getenv func(string) string) (Values, []error) {
	v := Defaults()
	var errs []error
	for _, s := range All {
		if value, ok := stored[s.Name]; ok {
			err := s.set(&v, strings.TrimSpace(value))
			if err == nil {
				continue
			}
			errs = append(errs, fmt.Errorf("%s=%q in the database must be %w", s.Name, value, err))
		}
		if value := strings.TrimSpace(getenv(s.Name)); value != "" {
			if err := s.set(&v, value); err != nil {
				errs = append(errs, fmt.Errorf("%s=%q must be %w", s.Name, value, err))
			}
		}
	}
	return v, errs
}

// printable: one line, nothing invisible.
func printable(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}
