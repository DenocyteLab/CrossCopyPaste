package db

// The server's own settings, kept in the database so a restore brings them
// back.

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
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

// settingPrefix marks the settings people change (internal/settings), so
// the server key is never one of them.
const settingPrefix = "CCOPY_"

// Settings returns the settings kept here, by name, like
// "CCOPY_PREMIUM_PRICE".
func (db *DB) Settings() (map[string]string, error) {
	rows, err := db.sql.Query(`SELECT key, value FROM settings WHERE substr(key, 1, ?) = ?`, len(settingPrefix), settingPrefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k string
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = string(v)
	}
	return out, rows.Err()
}

// SetSetting keeps a setting's value. Callers check it first.
func (db *DB) SetSetting(name, value string) error {
	if !strings.HasPrefix(name, settingPrefix) {
		return fmt.Errorf("%q isn't a setting", name)
	}
	_, err := db.sql.Exec(`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, name, []byte(value))
	return err
}

// UnsetSetting removes a setting, so the server goes back to its env file's
// value or the default. ErrNotFound: it wasn't set.
func (db *DB) UnsetSetting(name string) error {
	if !strings.HasPrefix(name, settingPrefix) {
		return fmt.Errorf("%q isn't a setting", name)
	}
	res, err := db.sql.Exec(`DELETE FROM settings WHERE key = ?`, name)
	return oneRow(res, err)
}
