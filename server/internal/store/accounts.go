package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Account is one person's keys (or one self-hosted server's). The server
// can't use them to read anything: LoginKey is a public key, and WrappedKey
// is the content key encrypted with a key only the owner can make. What else
// an account has (a Cloud account's email address, its plan) is kept by what
// plugs in, in its own tables.
type Account struct {
	ID         string
	KDF        string // JSON: how clients make the unlock key
	LoginKey   []byte // Ed25519 public key
	WrappedKey []byte // 60 bytes: an IV, then the key encrypted with AES-256-GCM
	Created    time.Time
	// Reports says whether its apps send problem reports (on unless its
	// owner turns them off).
	Reports bool
}

// AccountColumns are an account's columns, in ScanAccount's order, for a
// query that may join other tables ("accounts" or its alias "a").
const AccountColumns = `a.id, a.kdf, a.login_key, a.wrapped_key, a.created, a.reports`

// ScanAccount reads AccountColumns, then dest, from row: ErrNotFound if
// there's none.
func ScanAccount(row interface{ Scan(...any) error }, dest ...any) (Account, error) {
	var a Account
	var created sql.NullInt64
	err := row.Scan(append([]any{&a.ID, &a.KDF, &a.LoginKey, &a.WrappedKey, &created, &a.Reports}, dest...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	a.Created = FromMillis(created)
	return a, err
}

// CreateAccount adds an account with a new ID and returns it.
func (db *DB) CreateAccount(a Account) (Account, error) {
	err := db.Tx(func(tx *sql.Tx) error {
		var err error
		a, err = db.InsertAccount(tx, a)
		return err
	})
	return a, err
}

// InsertAccount is CreateAccount, in a transaction of the caller's: for
// what plugs in, to add its own row for the account at the same time.
func (db *DB) InsertAccount(tx *sql.Tx, a Account) (Account, error) {
	a.ID = NewUUID()
	a.Created = time.UnixMilli(db.now().UnixMilli()).UTC() // as it's stored
	a.Reports = true
	_, err := tx.Exec(`INSERT INTO accounts (id, kdf, login_key, wrapped_key, created) VALUES (?, ?, ?, ?, ?)`,
		a.ID, a.KDF, a.LoginKey, a.WrappedKey, a.Created.UnixMilli())
	return a, err
}

// Account returns an account by ID.
func (db *DB) Account(id string) (Account, error) {
	return ScanAccount(db.sql.QueryRow(`SELECT `+AccountColumns+` FROM accounts a WHERE a.id = ?`, id))
}

// OnlyAccount returns a self-hosted server's account: ErrNotFound means it
// isn't set up yet.
func (db *DB) OnlyAccount() (Account, error) {
	rows, err := db.sql.Query(`SELECT ` + AccountColumns + ` FROM accounts a LIMIT 2`)
	if err != nil {
		return Account{}, err
	}
	defer rows.Close()
	var all []Account
	for rows.Next() {
		a, err := ScanAccount(rows)
		if err != nil {
			return Account{}, err
		}
		all = append(all, a)
	}
	if err := rows.Err(); err != nil {
		return Account{}, err
	}
	switch len(all) {
	case 0:
		return Account{}, ErrNotFound
	case 1:
		return all[0], nil
	default:
		return Account{}, fmt.Errorf("the database has more than one account, but a self-hosted server has one")
	}
}

// SetReports turns an account's problem reports on or off, for all its devices.
func (db *DB) SetReports(accountID string, on bool) error {
	return OneRow(db.sql.Exec(`UPDATE accounts SET reports = ? WHERE id = ?`, on, accountID))
}

// SetKeys gives an account a new KDF, sign-in key and wrapped content key, in
// a transaction of the caller's, and ends its web sessions but keepSession
// (a cookie's value, or ""). What happens to its devices is the caller's.
func (db *DB) SetKeys(tx *sql.Tx, accountID, kdf string, loginKey, wrappedKey []byte, keepSession string) error {
	if err := OneRow(tx.Exec(`UPDATE accounts SET kdf = ?, login_key = ?, wrapped_key = ? WHERE id = ?`, kdf, loginKey, wrappedKey, accountID)); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM sessions WHERE account_id = ? AND hash != ?`, accountID, Hash(keepSession))
	return err
}

// ReplaceKeys gives an account a new sign-in key and wrapped content key,
// with a new content key, as when the self-hosted secret changes. Devices
// can't read clips any more, so they're removed, and the account's web
// sessions end except keepSession (a cookie's value, or "").
func (db *DB) ReplaceKeys(accountID, kdf string, loginKey, wrappedKey []byte, keepSession string) error {
	return db.Tx(func(tx *sql.Tx) error {
		if err := db.SetKeys(tx, accountID, kdf, loginKey, wrappedKey, keepSession); err != nil {
			return err
		}
		return db.RemoveDevices(tx, accountID)
	})
}

// RemoveDevices removes all of an account's devices, in a transaction of the
// caller's.
func (db *DB) RemoveDevices(tx *sql.Tx, accountID string) error {
	_, err := tx.Exec(`DELETE FROM devices WHERE account_id = ?`, accountID)
	return err
}

// DeleteAccount removes an account with its devices and sessions (and,
// through their foreign keys, the rows of other parts), in a transaction of
// the caller's.
func (db *DB) DeleteAccount(tx *sql.Tx, accountID string) error {
	return OneRow(tx.Exec(`DELETE FROM accounts WHERE id = ?`, accountID))
}
