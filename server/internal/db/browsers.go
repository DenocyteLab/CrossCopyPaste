package db

// Browsers that a passkey without PRF can unlock in (Cross Copy Paste Cloud):
// after the password was entered there once, the browser keeps a key, and the
// server keeps the content key wrapped with it. The server hands that out only
// when the passkey signs in, so neither can open anything alone. They go with
// the passkey, and when the password changes or is reset.

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	// BrowserTTL is how long a browser may go unused before it's forgotten.
	BrowserTTL = 90 * 24 * time.Hour
	// MaxBrowsers is how many one passkey may have: the one unused longest goes.
	MaxBrowsers = 20
)

// AddBrowser stores a browser for a passkey of the account's, replacing what
// it stored before. ErrNotFound means the account has no such passkey.
func (db *DB) AddBrowser(accountID string, credentialID, id, wrappedKey []byte) error {
	return db.tx(func(tx *sql.Tx) error {
		var passkeyID string
		err := tx.QueryRow(`SELECT id FROM passkeys WHERE credential_id = ? AND account_id = ?`, credentialID, accountID).Scan(&passkeyID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO browsers (passkey_id, id, wrapped_key, used) VALUES (?, ?, ?, ?)
			ON CONFLICT (passkey_id, id) DO UPDATE SET wrapped_key = excluded.wrapped_key, used = excluded.used`,
			passkeyID, id, wrappedKey, db.now().UnixMilli()); err != nil {
			if strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
				return ErrNotFound
			}
			return err
		}
		_, err = tx.Exec(`DELETE FROM browsers WHERE passkey_id = ?1 AND id NOT IN
			(SELECT id FROM browsers WHERE passkey_id = ?1 ORDER BY used DESC, rowid DESC LIMIT ?2)`, passkeyID, MaxBrowsers)
		return err
	})
}

// UseBrowser returns the content key wrapped for a browser, which counts as
// used (ErrNotFound if there's none, or it went unused too long).
func (db *DB) UseBrowser(passkeyID string, id []byte) ([]byte, error) {
	now := db.now()
	var wrapped []byte
	err := db.sql.QueryRow(`UPDATE browsers SET used = ? WHERE passkey_id = ? AND id = ? AND used > ? RETURNING wrapped_key`,
		now.UnixMilli(), passkeyID, id, now.Add(-BrowserTTL).UnixMilli()).Scan(&wrapped)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return wrapped, err
}

// PruneBrowsers forgets browsers that went unused too long.
func (db *DB) PruneBrowsers() error {
	_, err := db.sql.Exec(`DELETE FROM browsers WHERE used <= ?`, db.now().Add(-BrowserTTL).UnixMilli())
	return err
}
