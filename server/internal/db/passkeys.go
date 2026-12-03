package db

// Passkeys (Cross Copy Paste Cloud): WebAuthn credentials an account can sign
// in with. The server keeps their public keys, and the content key wrapped
// with a key only the passkey can make (its PRF output), when it has one.

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// MaxPasskeys is how many passkeys one account may have.
const MaxPasskeys = 20

var ErrTooManyPasskeys = errors.New("too many passkeys")

// Passkey is one of an account's passkeys.
type Passkey struct {
	ID           string
	AccountID    string
	CredentialID []byte
	PublicKey    []byte // a COSE_Key
	SignCount    uint32
	AAGUID       []byte
	Backup       bool
	Transports   []string
	Name         string
	WrappedKey   []byte // nil if the passkey can't unlock (no PRF)
	Created      time.Time
	LastUsed     time.Time
}

const passkeyColumns = `id, account_id, credential_id, public_key, sign_count, aaguid, backup, transports, name, wrapped_key, created, last_used`

func scanPasskey(row interface{ Scan(...any) error }) (Passkey, error) {
	var p Passkey
	var transports string
	var created, used sql.NullInt64
	err := row.Scan(&p.ID, &p.AccountID, &p.CredentialID, &p.PublicKey, &p.SignCount, &p.AAGUID, &p.Backup, &transports, &p.Name, &p.WrappedKey, &created, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return Passkey{}, ErrNotFound
	}
	if transports != "" {
		p.Transports = strings.Split(transports, ",")
	}
	p.Created, p.LastUsed = fromMs(created), fromMs(used)
	return p, err
}

// AddPasskey stores a new passkey for an account, with a new ID. ErrExists
// means that credential is already stored (for any account).
func (db *DB) AddPasskey(p Passkey) (Passkey, error) {
	p.ID = randomHex(8)
	p.Created = time.UnixMilli(db.now().UnixMilli()).UTC()
	err := db.tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM passkeys WHERE account_id = ?`, p.AccountID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPasskeys {
			return ErrTooManyPasskeys
		}
		_, err := tx.Exec(`INSERT INTO passkeys (id, account_id, credential_id, public_key, sign_count, aaguid, backup, transports, name, wrapped_key, created)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.AccountID, p.CredentialID, p.PublicKey, p.SignCount, p.AAGUID, p.Backup, strings.Join(p.Transports, ","), p.Name, p.WrappedKey, ms(p.Created))
		if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: passkeys.credential_id") {
			return ErrExists
		}
		if err != nil && strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return Passkey{}, err
	}
	return p, nil
}

// PasskeyByCredential finds a passkey by its credential ID.
func (db *DB) PasskeyByCredential(credentialID []byte) (Passkey, error) {
	return scanPasskey(db.sql.QueryRow(`SELECT `+passkeyColumns+` FROM passkeys WHERE credential_id = ?`, credentialID))
}

// Passkeys lists an account's passkeys, oldest first.
func (db *DB) Passkeys(accountID string) ([]Passkey, error) {
	rows, err := db.sql.Query(`SELECT `+passkeyColumns+` FROM passkeys WHERE account_id = ? ORDER BY created, id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Passkey
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UsedPasskey records a sign-in (or a confirmation) with a passkey, with its
// authenticator's new signature count.
func (db *DB) UsedPasskey(id string, signCount uint32) error {
	_, err := db.sql.Exec(`UPDATE passkeys SET sign_count = ?, last_used = ? WHERE id = ?`, signCount, db.now().UnixMilli(), id)
	return err
}

// RemovePasskey removes one of an account's passkeys.
func (db *DB) RemovePasskey(accountID, id string) error {
	res, err := db.sql.Exec(`DELETE FROM passkeys WHERE account_id = ? AND id = ?`, accountID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
