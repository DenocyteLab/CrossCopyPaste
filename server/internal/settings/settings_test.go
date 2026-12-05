package settings

import (
	"strings"
	"testing"
	"time"

	mailer "crosscopypaste/server/internal/mail"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDefaults(t *testing.T) {
	v, errs := Resolve(nil, env(nil))
	if len(errs) > 0 || v.Price != "$4.99" || v.TTL != 10*time.Minute || v.ClipBudget != 512<<20 || v.Contact != "" || len(v.EmailOff) != 0 ||
		v.MailFrom != "Cross Copy Paste <no-reply@crosscopypaste.com>" {
		t.Fatalf("%+v %v", v, errs)
	}
}

// The database wins; a bad value there falls back to the env file's, and says so.
func TestResolve(t *testing.T) {
	stored := map[string]string{
		"CCOPY_PREMIUM_PRICE": "$3.99",
		"CCOPY_TTL":           "forever",
		"CCOPY_CONTACT":       " Help@Example.com ",
		"CCOPY_EMAIL_SIGN_IN": "off",
		"CCOPY_EMAIL_EXISTS":  "OFF",
		"server_key":          "not a setting",
	}
	v, errs := Resolve(stored, env(map[string]string{"CCOPY_PREMIUM_PRICE": "$9", "CCOPY_TTL": "2m", "CCOPY_OPERATOR": "Jane Doe, USA", "CCOPY_EMAIL_EXISTS": "on"}))
	if v.Price != "$3.99" || v.TTL != 2*time.Minute || v.Contact != "help@example.com" || v.Operator != "Jane Doe, USA" ||
		!v.EmailOff[mailer.SignIn] || !v.EmailOff[mailer.Exists] || v.EmailOff[mailer.Passkey] {
		t.Fatalf("%+v", v)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "CCOPY_TTL") || !strings.Contains(errs[0].Error(), "database") {
		t.Fatalf("errors: %v", errs)
	}
	// An empty contact in the database means none, whatever the env file says.
	v, _ = Resolve(map[string]string{"CCOPY_CONTACT": ""}, env(map[string]string{"CCOPY_CONTACT": "support@example.com"}))
	if v.Contact != "" {
		t.Fatalf("contact %q", v.Contact)
	}
}

func TestCheck(t *testing.T) {
	good := map[string][]string{
		"CCOPY_PREMIUM_PRICE":  {"$4.99", "4,99 €"},
		"CCOPY_OPERATOR":       {"", "Jane Doe, USA"},
		"CCOPY_CONTACT":        {"", "support@example.com"},
		"CCOPY_MAIL_FROM":      {"Cross Copy Paste <no-reply@example.com>", "no-reply@example.com"},
		"CCOPY_TTL":            {"1s", "5m", "10m", "1h", "24h"},
		"CCOPY_CLIP_BUDGET":    {"1048576", "536870912"},
		"CCOPY_EMAIL_PASSWORD": {"on", "off", "Off"},
	}
	bad := map[string][]string{
		"CCOPY_PREMIUM_PRICE":  {"", "free", "$4.99 and some more words"},
		"CCOPY_OPERATOR":       {"Jane\nDoe"},
		"CCOPY_CONTACT":        {"support", "Help <support@example.com>", "a@localhost"},
		"CCOPY_MAIL_FROM":      {"", "nobody"},
		"CCOPY_TTL":            {"0s", "24h1s", "48h", "soon"},
		"CCOPY_CLIP_BUDGET":    {"1000", "lots"},
		"CCOPY_EMAIL_PASSWORD": {"yes", ""},
		"CCOPY_NOPE":           {"x"},
	}
	for name, values := range good {
		for _, value := range values {
			if err := Check(name, value); err != nil {
				t.Errorf("%s=%q: %v", name, value, err)
			}
		}
	}
	for name, values := range bad {
		for _, value := range values {
			if err := Check(name, value); err == nil {
				t.Errorf("%s=%q was taken", name, value)
			}
		}
	}
}

// Every email setting turns off one email, and none is a code.
func TestEmails(t *testing.T) {
	for name, kind := range Emails {
		if _, ok := Find(name); !ok {
			t.Errorf("%s isn't listed", name)
		}
		if kind == mailer.Confirm || kind == mailer.Reset {
			t.Errorf("%s turns off codes", name)
		}
	}
}
