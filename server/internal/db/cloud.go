package db

// What Cross Copy Paste Cloud adds: one-time codes sent by email, changing
// an account's keys, plans and deleting accounts.

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"time"
)

// Purposes of email codes.
const (
	CodeSignup = "signup"
	CodeReset  = "reset"
	CodeEmail  = "email" // a link to confirm a new address (email.go), for the limits on sending
)

// CodeTries is how many wrong guesses a code survives.
const CodeTries = 5

// CodeGuesses is how many wrong codes an address may have for a purpose in
// guessesFor, however many codes are sent. After that none works until it's over.
const (
	CodeGuesses = 10
	guessesFor  = 24 * time.Hour
)

var (
	ErrWrongCode    = errors.New("wrong or expired code")
	ErrTooManyCodes = errors.New("too many wrong codes")
)

// SetCode stores the code just emailed to an address for a purpose,
// replacing any earlier one. hash is an HMAC of the code (the code itself
// is never stored).
func (db *DB) SetCode(email, purpose string, hash []byte, ttl time.Duration) error {
	_, err := db.sql.Exec(`INSERT INTO email_codes (email, purpose, code_hash, expires, tries) VALUES (?, ?, ?, ?, 0)
		ON CONFLICT (email, purpose) DO UPDATE SET code_hash = excluded.code_hash, expires = excluded.expires, tries = 0`,
		email, purpose, hash, db.now().Add(ttl).UnixMilli())
	return err
}

// UseCode checks a code someone typed (as its HMAC, like SetCode's). A right
// one works once; each wrong guess counts, and after CodeTries the code is
// gone. ErrWrongCode covers wrong, used, expired and never sent alike, and so
// does what counts towards ErrTooManyCodes.
func (db *DB) UseCode(email, purpose string, hash []byte) error {
	ok, blocked := false, false
	err := db.tx(func(tx *sql.Tx) (err error) {
		now := db.now().UnixMilli()
		var wrong int
		var since int64
		err = tx.QueryRow(`SELECT wrong, since FROM code_guesses WHERE email = ? AND purpose = ?`, email, purpose).Scan(&wrong, &since)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err != nil || now-since >= guessesFor.Milliseconds() {
			wrong, since = 0, now
		}
		if wrong >= CodeGuesses {
			blocked = true
			return nil
		}
		defer func() {
			if err != nil {
				return
			}
			if ok {
				_, err = tx.Exec(`DELETE FROM code_guesses WHERE email = ? AND purpose = ?`, email, purpose)
				return
			}
			_, err = tx.Exec(`INSERT INTO code_guesses (email, purpose, wrong, since) VALUES (?, ?, ?, ?)
				ON CONFLICT (email, purpose) DO UPDATE SET wrong = excluded.wrong, since = excluded.since`, email, purpose, wrong+1, since)
		}()
		var want []byte
		var expires int64
		var tries int
		err = tx.QueryRow(`SELECT code_hash, expires, tries FROM email_codes WHERE email = ? AND purpose = ?`, email, purpose).Scan(&want, &expires, &tries)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case db.now().UnixMilli() >= expires:
		case subtle.ConstantTimeCompare(want, hash) == 1:
			ok = true
		case tries+1 < CodeTries:
			_, err := tx.Exec(`UPDATE email_codes SET tries = tries + 1 WHERE email = ? AND purpose = ?`, email, purpose)
			return err
		}
		_, err = tx.Exec(`DELETE FROM email_codes WHERE email = ? AND purpose = ?`, email, purpose)
		return err
	})
	if err != nil {
		return err
	}
	switch {
	case blocked:
		return ErrTooManyCodes
	case !ok:
		return ErrWrongCode
	}
	return nil
}

// PruneCodes drops emailed codes and links that have expired, with the
// addresses they were for, and wrong guesses from too long ago to count.
func (db *DB) PruneCodes() error {
	now := db.now()
	_, err := db.sql.Exec(`DELETE FROM email_codes WHERE expires <= ?`, now.UnixMilli())
	_, err2 := db.sql.Exec(`DELETE FROM code_guesses WHERE since <= ?`, now.Add(-guessesFor).UnixMilli())
	_, err3 := db.sql.Exec(`DELETE FROM email_changes WHERE expires <= ?`, now.UnixMilli())
	return errors.Join(err, err2, err3)
}

// ChangeKeys gives an account new keys for a new password: the same content
// key, wrapped again. Devices and passkeys carry on, but browsers that skip the
// password ask for the new one, and the account's web sessions end, except
// keepSession (a cookie's value, or "").
func (db *DB) ChangeKeys(accountID, kdf string, loginKey, wrappedKey []byte, keepSession string) error {
	return db.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE accounts SET kdf = ?, login_key = ?, wrapped_key = ?, password_changed = ? WHERE id = ?`,
			kdf, loginKey, wrappedKey, db.now().UnixMilli(), accountID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(`DELETE FROM sessions WHERE account_id = ? AND hash != ?`, accountID, hash(keepSession)); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM browsers WHERE passkey_id IN (SELECT id FROM passkeys WHERE account_id = ?)`, accountID)
		return err
	})
}

// ResetKeys gives an account new keys after a forgotten password, with a
// new content key: its devices and passkeys can't open it, so they're
// removed, and every web session ends.
func (db *DB) ResetKeys(accountID, kdf string, loginKey, wrappedKey []byte) error {
	return db.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE accounts SET kdf = ?, login_key = ?, wrapped_key = ?, password_changed = ? WHERE id = ?`,
			kdf, loginKey, wrappedKey, db.now().UnixMilli(), accountID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		for _, table := range []string{"devices", "passkeys", "sessions"} {
			if _, err := tx.Exec(`DELETE FROM `+table+` WHERE account_id = ?`, accountID); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetAccountPlan moves an account to a plan (a purchase, a refund, or by
// hand). Devices over the new plan's limit keep working.
func (db *DB) SetAccountPlan(accountID, plan string) error {
	if _, err := db.Plan(plan); err != nil {
		return err
	}
	res, err := db.sql.Exec(`UPDATE accounts SET plan = ? WHERE id = ?`, plan, accountID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAccount removes an account with its devices, sessions and passkeys,
// and any code emailed to its address. A suspended account's address is
// barred, so deleting it isn't a way back in.
func (db *DB) DeleteAccount(accountID string) error {
	acct, err := db.Account(accountID)
	if err != nil {
		return err
	}
	var barred []byte
	if !acct.Suspended.IsZero() && acct.Email != "" {
		if barred, err = db.barHash(acct.Email); err != nil {
			return err
		}
	}
	return db.tx(func(tx *sql.Tx) error {
		if barred != nil {
			if _, err := tx.Exec(`INSERT INTO barred (hash, created) VALUES (?, ?) ON CONFLICT DO NOTHING`, barred, db.now().UnixMilli()); err != nil {
				return err
			}
		}
		for _, table := range []string{"email_codes", "code_guesses"} {
			if _, err := tx.Exec(`DELETE FROM `+table+` WHERE email = (SELECT email FROM accounts WHERE id = ?)`, accountID); err != nil {
				return err
			}
		}
		res, err := tx.Exec(`DELETE FROM accounts WHERE id = ?`, accountID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// AddSignedInDevice adds a device that signed in with the account's password
// (or a passkey) rather than a setup code: it gets its own token at once.
// An account has at most limit devices (ErrTooManyDevices). If install is one
// it already has (its app was installed again), that one gets the new token and
// keeps its place and name.
func (db *DB) AddSignedInDevice(accountID, name string, install []byte, limit int) (Device, string, error) {
	token := RandomToken()
	now := db.now().UTC()
	d := Device{ID: randomHex(8), AccountID: accountID, Name: name, Created: now}
	err := db.tx(func(tx *sql.Tx) error {
		if err := purgeExpired(tx, accountID, now); err != nil {
			return err
		}
		if len(install) > 0 {
			again, err := scanDevice(tx.QueryRow(`SELECT `+deviceColumns+` FROM devices WHERE account_id = ? AND install = ?`, accountID, install))
			switch {
			case err == nil:
				d = again
				d.SetupExpires = time.Time{}
				_, err = tx.Exec(`UPDATE devices SET token_hash = ?, setup_hash = NULL, setup_expires = NULL WHERE id = ?`, hash(token), d.ID)
				return err
			case !errors.Is(err, ErrNotFound):
				return err
			}
		}
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM devices WHERE account_id = ?`, accountID).Scan(&n); err != nil {
			return err
		}
		if n >= limit {
			return ErrTooManyDevices
		}
		_, err := tx.Exec(`INSERT INTO devices (id, account_id, name, token_hash, created, install) VALUES (?, ?, ?, ?, ?, ?)`,
			d.ID, accountID, name, hash(token), ms(now), install)
		return err
	})
	if err != nil {
		return Device{}, "", err
	}
	return d, token, nil
}
