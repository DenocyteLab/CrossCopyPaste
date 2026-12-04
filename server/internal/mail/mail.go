// Package mail is the email Cross Copy Paste Cloud sends: codes people ask
// for and notices about their account's security (the designs are on the
// design canvas's Emails page). Nothing else is ever emailed. Every email
// has a plain-text and an HTML version with the same words, the logo
// embedded (so it shows even when images are blocked), and no tracking.
package mail

import (
	"context"
	"strings"
	"time"
)

// Kind is which email.
type Kind string

const (
	Confirm Kind = "confirm" // the code for creating an account
	Exists  Kind = "exists"  // someone tried to create an account the address already has
	Reset   Kind = "reset"   // the code for resetting a forgotten password
	Changed Kind = "changed" // the password was changed (or reset)
	Deleted Kind = "deleted" // the account was deleted
	Passkey Kind = "passkey" // a passkey was added
	SignIn  Kind = "sign-in" // the account was signed in to
	Barred  Kind = "barred"  // someone tried to create an account with an address that can't have one

	ConfirmEmail Kind = "confirm-email" // the link that moves an account to a new address
	EmailChanged Kind = "email-changed" // to the old address: the account moved to a new one
)

// Message is one email to send.
type Message struct {
	To       string
	Kind     Kind
	Code     string    // Confirm and Reset: 6 digits
	When     time.Time // Changed, Passkey, SignIn
	Where    string    // Changed, Passkey, SignIn: like "Cross Copy Paste for Windows" or "a web browser"
	WasReset bool      // Changed: reset with a code, not changed with the old password
	Name     string    // Passkey: what it's called in the account, like "iCloud Keychain"; SignIn: the device, like "Pixel 9" or "Chrome on Windows"
	How      string    // SignIn: "Password", "Passkey" or "Setup code"
	Barred   bool      // Deleted: the address can't be used for a new account
	Contact  string    // Barred, Deleted when Barred, EmailChanged: the address for questions ("" for none)
	Address  string    // ConfirmEmail: the account's address now; EmailChanged: its new one
	Token    string    // ConfirmEmail: the token in the link that makes the change
}

// Sender sends emails.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// Log is a Sender for development: it writes each email's subject to the
// log instead, codes included. Never use it where people sign up for real.
type Log struct {
	Logf func(format string, args ...any)
}

func (l Log) Send(_ context.Context, m Message) error {
	subject := Subject(m)
	l.Logf("email (not sent: no email service is set up) to %s: %q", maskAddress(m.To), subject)
	if m.Token != "" {
		l.Logf("its link: /confirm-email#%s", m.Token)
	}
	return nil
}

// Masked is text for the log, with an address in it shortened.
func Masked(text, address string) string {
	return strings.ReplaceAll(text, address, maskAddress(address))
}

// maskAddress shortens an address for the log: "ana@example.com" is
// "a••@example.com".
func maskAddress(a string) string {
	user, domain, ok := strings.Cut(a, "@")
	if !ok || user == "" {
		return "•••"
	}
	r := []rune(user)
	return string(r[0]) + strings.Repeat("•", min(len(r)-1, 3)) + "@" + domain
}
