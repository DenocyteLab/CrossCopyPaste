package db

// Changing an account's email address (Cloud). Its owner asks, with the
// password; a link goes to the new address; opening it makes the change. The
// link's token is stored only as a hash.

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	// EmailChangeTTL is how long a link to confirm a new address works.
	EmailChangeTTL = 24 * time.Hour
	// EmailChangeEvery is how often an account's owner may change its address.
	EmailChangeEvery = 30 * 24 * time.Hour
)

// ErrUnknownLink is a link that's wrong, used, cancelled or too old.
var ErrUnknownLink = errors.New("unknown, used or expired link")

// EmailChange is a change of address waiting for its link to be opened.
type EmailChange struct {
	NewEmail string
	Expires  time.Time
}

// StartEmailChange starts changing an account's address, in place of any
// change already waiting, and returns the link's token. Callers check the
// address first.
func (db *DB) StartEmailChange(accountID, newEmail string) (string, EmailChange, error) {
	token := RandomToken()
	c := EmailChange{NewEmail: newEmail, Expires: time.UnixMilli(db.now().Add(EmailChangeTTL).UnixMilli()).UTC()}
	_, err := db.sql.Exec(`INSERT INTO email_changes (account_id, new_email, token_hash, expires) VALUES (?, ?, ?, ?)
		ON CONFLICT (account_id) DO UPDATE SET new_email = excluded.new_email, token_hash = excluded.token_hash, expires = excluded.expires`,
		accountID, newEmail, hash(token), c.Expires.UnixMilli())
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
		return "", EmailChange{}, ErrNotFound
	}
	return token, c, err
}

// PendingEmailChange returns the change waiting for an account's link.
// ErrNotFound: there's none, or its link is too old.
func (db *DB) PendingEmailChange(accountID string) (EmailChange, error) {
	var c EmailChange
	var expires int64
	err := db.sql.QueryRow(`SELECT new_email, expires FROM email_changes WHERE account_id = ?`, accountID).Scan(&c.NewEmail, &expires)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return EmailChange{}, ErrNotFound
	case err != nil:
		return EmailChange{}, err
	case !db.now().Before(time.UnixMilli(expires)):
		return EmailChange{}, ErrNotFound
	}
	c.Expires = time.UnixMilli(expires).UTC()
	return c, nil
}

// CancelEmailChange drops the change waiting for an account's link, if any.
func (db *DB) CancelEmailChange(accountID string) error {
	_, err := db.sql.Exec(`DELETE FROM email_changes WHERE account_id = ?`, accountID)
	return err
}

// FinishEmailChange makes the change a link is for, once, and returns the
// account as it was (with its old address) and the new address. Errors:
// ErrUnknownLink; ErrExists if the new address has an account by now, or
// is barred; ErrSuspended if the account is. Each ends the change.
func (db *DB) FinishEmailChange(token string) (Account, string, error) {
	var accountID, newEmail string
	var expires int64
	err := db.sql.QueryRow(`SELECT account_id, new_email, expires FROM email_changes WHERE token_hash = ?`, hash(token)).Scan(&accountID, &newEmail, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, "", ErrUnknownLink
	} else if err != nil {
		return Account{}, "", err
	}
	drop := func(e error) (Account, string, error) {
		if err := db.CancelEmailChange(accountID); err != nil {
			return Account{}, "", err
		}
		return Account{}, "", e
	}
	if !db.now().Before(time.UnixMilli(expires)) {
		return drop(ErrUnknownLink)
	}
	acct, err := db.Account(accountID)
	if err != nil {
		return Account{}, "", err
	}
	if !acct.Suspended.IsZero() {
		return drop(ErrSuspended)
	}
	switch barred, err := db.Barred(newEmail); {
	case err != nil:
		return Account{}, "", err
	case barred:
		return drop(ErrExists)
	}
	err = db.tx(func(tx *sql.Tx) error {
		// Only if the link is still the one waiting (not replaced or cancelled meanwhile).
		res, err := tx.Exec(`DELETE FROM email_changes WHERE token_hash = ?`, hash(token))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrUnknownLink
		}
		_, err = tx.Exec(`UPDATE accounts SET email = ?, email_changed = ? WHERE id = ?`, newEmail, db.now().UnixMilli(), accountID)
		if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: accounts.email") {
			return ErrExists
		}
		return err
	})
	if errors.Is(err, ErrExists) {
		return drop(ErrExists)
	}
	if err != nil {
		return Account{}, "", err
	}
	return acct, newEmail, nil
}
