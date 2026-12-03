package db

// The server's own settings, kept in the database so a restore brings them
// back.

import (
	"database/sql"
	"errors"
)

// ServerKey is a random 32-byte key the server makes once and keeps: it
// signs email codes (so the database never holds a code), and makes the
// stand-in salts for addresses without an account.
func (db *DB) ServerKey() ([]byte, error) {
	var key []byte
	err := db.sql.QueryRow(`SELECT value FROM settings WHERE key = 'server_key'`).Scan(&key)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if _, err := db.sql.Exec(`INSERT INTO settings (key, value) VALUES ('server_key', ?) ON CONFLICT DO NOTHING`, randomBytes(32)); err != nil {
		return nil, err
	}
	err = db.sql.QueryRow(`SELECT value FROM settings WHERE key = 'server_key'`).Scan(&key)
	return key, err
}
