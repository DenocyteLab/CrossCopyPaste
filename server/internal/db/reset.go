package db

// Starting over: for trying things out before there are real people on it.

import (
	"database/sql"
	"fmt"
	"os"
)

// Counts is how much there is in the database.
type Counts struct{ Accounts, Devices, Passkeys, Promos int }

// Count counts what Reset would delete.
func (db *DB) Count() (c Counts, err error) {
	err = db.sql.QueryRow(`SELECT (SELECT count(*) FROM accounts), (SELECT count(*) FROM devices), (SELECT count(*) FROM passkeys), (SELECT count(*) FROM promo_codes)`).
		Scan(&c.Accounts, &c.Devices, &c.Passkeys, &c.Promos)
	return c, err
}

// Backup copies the database to a new file, which only the server's user can
// read.
func (db *DB) Backup(path string) error {
	// Made first, so that it's never readable by others: SQLite fills an empty file.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	if _, err := db.sql.Exec(`VACUUM INTO ?`, path); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

// Reset deletes every account, with its devices, passkeys and sessions, every
// emailed code and promo code, and the barred addresses, and puts the plans
// back to their defaults. The server's own key stays (the running server has
// it in memory), and so do the settings, like the env file's.
func (db *DB) Reset() error {
	err := db.tx(func(tx *sql.Tx) error {
		for _, q := range []string{
			// An account's devices, sessions and passkeys go with it.
			`DELETE FROM accounts`,
			`DELETE FROM email_codes`,
			`DELETE FROM code_guesses`,
			`DELETE FROM promo_codes`,
			`DELETE FROM barred`,
			`UPDATE plans SET clip_bytes = 16384, devices = 3 WHERE name = 'free'`,
			`UPDATE plans SET clip_bytes = 1048576, devices = 24 WHERE name = 'premium'`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Nothing of it stays in the files either.
	for _, q := range []string{`VACUUM`, `PRAGMA wal_checkpoint(TRUNCATE)`} {
		if _, err := db.sql.Exec(q); err != nil {
			return fmt.Errorf("everything is deleted, but tidying the files up failed: %w", err)
		}
	}
	return nil
}
