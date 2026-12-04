package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Account is one person's (or one self-hosted server's) keys. The server
// can't use them to read anything: LoginKey is a public key, and WrappedKey
// is the content key encrypted with a key only the owner can make.
type Account struct {
	ID         string
	Email      string // "" for a self-hosted server
	KDF        string // JSON: how clients make the unlock key
	LoginKey   []byte // Ed25519 public key
	WrappedKey []byte // 60 bytes: an IV, then the key encrypted with AES-256-GCM
	Plan       string // on the Cloud: PlanFree or PlanPremium
	// PasswordChanged is when the Cloud account's password was set (zero
	// when self-hosted).
	PasswordChanged time.Time
	// Suspended is when the Cloud account was suspended; zero: it isn't.
	Suspended time.Time
	// EmailChanged is when its owner last changed its address; zero: never.
	EmailChanged time.Time
	// Reports says whether its apps send problem reports (on unless its
	// owner turns them off).
	Reports bool
}

const accountColumns = `id, coalesce(email, ''), kdf, login_key, wrapped_key, plan, password_changed, suspended, email_changed, reports`

func scanAccount(row interface{ Scan(...any) error }) (Account, error) {
	var a Account
	var changed, suspended, emailChanged sql.NullInt64
	err := row.Scan(&a.ID, &a.Email, &a.KDF, &a.LoginKey, &a.WrappedKey, &a.Plan, &changed, &suspended, &emailChanged, &a.Reports)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	a.PasswordChanged, a.Suspended, a.EmailChanged = fromMs(changed), fromMs(suspended), fromMs(emailChanged)
	return a, err
}

// CreateAccount adds an account with a new ID and returns it. ErrExists means
// the email address already has one.
func (db *DB) CreateAccount(a Account) (Account, error) {
	a.ID = newUUID()
	if a.Plan == "" {
		a.Plan = PlanFree
	}
	now := time.UnixMilli(db.now().UnixMilli()).UTC() // as it's stored
	var email any
	if a.Email != "" {
		email = a.Email
		a.PasswordChanged = now
	}
	_, err := db.sql.Exec(`INSERT INTO accounts (id, email, kdf, login_key, wrapped_key, plan, created, password_changed) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, email, a.KDF, a.LoginKey, a.WrappedKey, a.Plan, now.UnixMilli(), ms(a.PasswordChanged))
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: accounts.email") {
		return Account{}, ErrExists
	}
	return a, err
}

// AccountByEmail returns the account with an email address (ErrNotFound if
// there's none). Addresses are compared as stored: callers tidy them first.
func (db *DB) AccountByEmail(email string) (Account, error) {
	return scanAccount(db.sql.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE email = ?`, email))
}

// Account returns an account by ID.
func (db *DB) Account(id string) (Account, error) {
	return scanAccount(db.sql.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE id = ?`, id))
}

// OnlyAccount returns a self-hosted server's account: ErrNotFound means it
// isn't set up yet.
func (db *DB) OnlyAccount() (Account, error) {
	rows, err := db.sql.Query(`SELECT ` + accountColumns + ` FROM accounts LIMIT 2`)
	if err != nil {
		return Account{}, err
	}
	defer rows.Close()
	var all []Account
	for rows.Next() {
		a, err := scanAccount(rows)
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
	res, err := db.sql.Exec(`UPDATE accounts SET reports = ? WHERE id = ?`, on, accountID)
	return oneRow(res, err)
}

// ReplaceKeys gives an account a new sign-in key and wrapped content key, as
// when the self-hosted secret changes. With a new content key the devices
// can't read clips any more, so they're removed, and so are the account's
// web sessions except keepSession (a cookie's value, or "").
func (db *DB) ReplaceKeys(accountID string, loginKey, wrappedKey []byte, keepSession string) error {
	return db.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE accounts SET login_key = ?, wrapped_key = ? WHERE id = ?`, loginKey, wrappedKey, accountID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(`DELETE FROM devices WHERE account_id = ?`, accountID); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM sessions WHERE account_id = ? AND hash != ?`, accountID, hash(keepSession))
		return err
	})
}
