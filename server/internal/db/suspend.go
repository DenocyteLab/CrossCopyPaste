package db

// Suspended accounts, and barred addresses (Cloud).
//
// A suspended account can't be used: its devices and browsers are turned away
// until it's unsuspended, though its owner may still delete it. A barred
// address can't be used to sign up. Barred addresses are kept as HMACs with
// the server key, never as the addresses themselves.

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
)

// SuspendAccount suspends an account. Suspending it again keeps the first time.
func (db *DB) SuspendAccount(accountID string) error {
	res, err := db.sql.Exec(`UPDATE accounts SET suspended = coalesce(suspended, ?) WHERE id = ?`, db.now().UnixMilli(), accountID)
	return oneRow(res, err)
}

// UnsuspendAccount lets an account be used again.
func (db *DB) UnsuspendAccount(accountID string) error {
	res, err := db.sql.Exec(`UPDATE accounts SET suspended = NULL WHERE id = ?`, accountID)
	return oneRow(res, err)
}

// Suspended reports whether an account is suspended. An account that doesn't
// exist isn't.
func (db *DB) Suspended(accountID string) (bool, error) {
	var suspended sql.NullInt64
	err := db.sql.QueryRow(`SELECT suspended FROM accounts WHERE id = ?`, accountID).Scan(&suspended)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return suspended.Valid, err
}

// Bar stops an address from being used to sign up. Barring it again does
// nothing. It doesn't touch an account the address already has.
func (db *DB) Bar(email string) error {
	h, err := db.barHash(email)
	if err != nil {
		return err
	}
	_, err = db.sql.Exec(`INSERT INTO barred (hash, created) VALUES (?, ?) ON CONFLICT DO NOTHING`, h, db.now().UnixMilli())
	return err
}

// Unbar lets an address sign up again. ErrNotFound: it wasn't barred.
func (db *DB) Unbar(email string) error {
	h, err := db.barHash(email)
	if err != nil {
		return err
	}
	res, err := db.sql.Exec(`DELETE FROM barred WHERE hash = ?`, h)
	return oneRow(res, err)
}

// Barred reports whether an address may not sign up.
func (db *DB) Barred(email string) (bool, error) {
	h, err := db.barHash(email)
	if err != nil {
		return false, err
	}
	var n int
	err = db.sql.QueryRow(`SELECT count(*) FROM barred WHERE hash = ?`, h).Scan(&n)
	return n > 0, err
}

// barHash is how an address is kept in the barred list: an HMAC with the
// server key. Addresses are compared as stored: callers tidy them first.
func (db *DB) barHash(email string) ([]byte, error) {
	key, err := db.ServerKey()
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, key)
	for _, p := range []string{"barred address", email} {
		m.Write([]byte(p))
		m.Write([]byte{0})
	}
	return m.Sum(nil), nil
}

// oneRow turns an update that changed no row into ErrNotFound.
func oneRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
