package store

// Devices: each has its own random token, stored only as a SHA-256 hash.
//
// A new device starts with a one-time setup token (in its setup code). Its
// first request, POST /device/claim, swaps that for the device's own token and
// the content key, wrapped with a secret that's only in the setup code. Once the
// device has used its own token, the setup token and the wrapped key are gone. So
// a setup code left in a clipboard history or a screenshot opens nothing.

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"time"
)

// SetupTTL is how long a new device's setup code works, unused.
const SetupTTL = 10 * time.Minute

// Device is one device of an account. LastAction is "sent", "received" or
// "cleared".
type Device struct {
	ID           string
	AccountID    string
	Name         string
	App          string // like "android/0.2.0"
	Host         string // the address it last reached the server at
	Created      time.Time
	SetupExpires time.Time // set until it first uses its own token
	LastSeen     time.Time
	LastAction   string
	LastChars    int
	LastActionAt time.Time
}

// Pending reports whether the device hasn't finished setting up: it hasn't
// claimed its own token, or hasn't used it yet.
func (d *Device) Pending() bool { return !d.SetupExpires.IsZero() }

const deviceColumns = `id, account_id, name, app, host, created, setup_expires, last_seen, last_action, last_chars, last_action_at`

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device
	var created, expires, seen, actionAt sql.NullInt64
	err := row.Scan(&d.ID, &d.AccountID, &d.Name, &d.App, &d.Host, &created, &expires, &seen, &d.LastAction, &d.LastChars, &actionAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	d.Created, d.SetupExpires, d.LastSeen, d.LastActionAt = FromMillis(created), FromMillis(expires), FromMillis(seen), FromMillis(actionAt)
	return d, err
}

// AddDevice adds a device to an account and returns it with its setup token,
// which isn't stored and can't be shown again. The device must claim its own
// token with it within SetupTTL. wrapped is the content key, wrapped with a
// secret in its setup code, which it gets when it does. An account has at most
// limit devices, counting those still setting up (ErrTooManyDevices).
func (db *DB) AddDevice(accountID, name string, wrapped []byte, limit int) (Device, string, error) {
	token := RandomToken()
	now := db.now().UTC()
	d := Device{ID: RandomHex(8), AccountID: accountID, Name: name, Created: now, SetupExpires: now.Add(SetupTTL)}
	err := db.Tx(func(tx *sql.Tx) error {
		if err := purgeExpired(tx, accountID, now); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM devices WHERE account_id = ?`, accountID).Scan(&n); err != nil {
			return err
		}
		if n >= limit {
			return ErrTooManyDevices
		}
		_, err := tx.Exec(`INSERT INTO devices (id, account_id, name, setup_hash, setup_key, setup_expires, created) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			d.ID, accountID, name, Hash(token), wrapped, Millis(d.SetupExpires), Millis(now))
		return err
	})
	if err != nil {
		return Device{}, "", err
	}
	return d, token, nil
}

// AddSignedInDevice adds a device that signed in with the account's password
// (or another way to sign in) rather than a setup code: it gets its own token at once.
// An account has at most limit devices (ErrTooManyDevices). If install is one
// it already has (its app was installed again), that one gets the new token and
// keeps its place and name.
func (db *DB) AddSignedInDevice(accountID, name string, install []byte, limit int) (Device, string, error) {
	token := RandomToken()
	now := db.now().UTC()
	d := Device{ID: RandomHex(8), AccountID: accountID, Name: name, Created: now}
	err := db.Tx(func(tx *sql.Tx) error {
		if err := purgeExpired(tx, accountID, now); err != nil {
			return err
		}
		if len(install) > 0 {
			again, err := scanDevice(tx.QueryRow(`SELECT `+deviceColumns+` FROM devices WHERE account_id = ? AND install = ?`, accountID, install))
			switch {
			case err == nil:
				d = again
				d.SetupExpires = time.Time{}
				// Signed in again where a setup code was claimed: what that code
				// left (the key wrapped with its secret) goes now, not never.
				_, err = tx.Exec(`UPDATE devices SET token_hash = ?, setup_hash = NULL, setup_key = NULL, setup_expires = NULL, claim_hash = NULL WHERE id = ?`, Hash(token), d.ID)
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
			d.ID, accountID, name, Hash(token), Millis(now), install)
		return err
	})
	if err != nil {
		return Device{}, "", err
	}
	return d, token, nil
}

// purgeExpired drops an account's devices whose setup code lapsed unused.
func purgeExpired(tx *sql.Tx, accountID string, now time.Time) error {
	_, err := tx.Exec(`DELETE FROM devices WHERE account_id = ? AND setup_expires IS NOT NULL AND setup_expires <= ?`, accountID, now.UnixMilli())
	return err
}

// PruneDevices drops the devices of every account whose setup code lapsed unused,
// and the wrapped keys that waited for them.
func (db *DB) PruneDevices() error {
	_, err := db.sql.Exec(`DELETE FROM devices WHERE setup_expires IS NOT NULL AND setup_expires <= ?`, db.now().UnixMilli())
	return err
}

// ClaimDevice swaps a setup token for the device's own token. claim is a
// random value the app made for this code: the app may claim again with it
// (if the answer got lost) until the device first uses its own token, and
// each claim replaces the previous token. Another value gets
// ErrClaimedElsewhere. With the token comes the
// content key, wrapped with a secret that's only in the setup code. allowed,
// if set, may refuse the account (it's suspended, say): its error is
// returned, and nothing changes.
func (db *DB) ClaimDevice(setupToken string, claim []byte, allowed func(accountID string) error, install func(accountID string) []byte) (d Device, token string, wrapped []byte, err error) {
	token = RandomToken()
	now := db.now()
	// A plain read first: an unknown token (a scanner, a flood) never takes
	// the write lock. Then allowed, still outside the transaction: it may use
	// the database itself, and mustn't wait for the write lock, or a
	// connection, that the transaction holds. (A device never moves to
	// another account.)
	var accountID string
	err = db.sql.QueryRow(`SELECT account_id FROM devices WHERE setup_hash = ?`, Hash(setupToken)).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, "", nil, ErrUnknownSetup
	} else if err != nil {
		return Device{}, "", nil, err
	}
	if allowed != nil {
		if err := allowed(accountID); err != nil {
			return Device{}, "", nil, err
		}
	}
	expired := false
	err = db.Tx(func(tx *sql.Tx) error {
		var err error
		d, err = scanDevice(tx.QueryRow(`SELECT `+deviceColumns+` FROM devices WHERE setup_hash = ?`, Hash(setupToken)))
		switch {
		case errors.Is(err, ErrNotFound):
			return ErrUnknownSetup
		case err != nil:
			return err
		case !now.Before(d.SetupExpires):
			expired = true
			return purgeExpired(tx, d.AccountID, now)
		}
		var claimed []byte
		if err := tx.QueryRow(`SELECT setup_key, claim_hash FROM devices WHERE id = ?`, d.ID).Scan(&wrapped, &claimed); err != nil {
			return err
		}
		// Claimed before: only by the same app again (its answer got lost),
		// which sends the same value. Someone who copied the code can't take
		// the device's place unnoticed: the device itself is refused.
		if claimed != nil && subtle.ConstantTimeCompare(claimed, Hash(string(claim))) != 1 {
			return ErrClaimedElsewhere
		}
		// The same phone, set up again: its old place goes.
		var which []byte
		if install != nil {
			which = install(d.AccountID)
		}
		if len(which) > 0 {
			if _, err := tx.Exec(`DELETE FROM devices WHERE account_id = ? AND install = ? AND id <> ?`, d.AccountID, which, d.ID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`UPDATE devices SET token_hash = ?, install = ?, claim_hash = ? WHERE id = ?`, Hash(token), which, Hash(string(claim)), d.ID)
		return err
	})
	switch {
	case errors.Is(err, ErrClaimedElsewhere):
		return Device{ID: d.ID, AccountID: d.AccountID}, "", nil, err // for the problem line
	case err != nil:
		return Device{}, "", nil, err
	case expired:
		return Device{}, "", nil, ErrUnknownSetup
	}
	return d, token, wrapped, nil
}

// AuthenticateDevice finds the device a token belongs to and notes that it
// was seen (with which app, at which address). A new device's first request
// with its own token completes its setup: its setup token stops working, and
// the wrapped content key that came with it goes. ErrNotFound: no device has
// that token (any other error: the database couldn't say, so the token may
// well be good).
func (db *DB) AuthenticateDevice(token, app, host string) (Device, error) {
	d, err := scanDevice(db.sql.QueryRow(`SELECT `+deviceColumns+` FROM devices WHERE token_hash = ?`, Hash(token)))
	if err != nil {
		return Device{}, err
	}
	now := db.now().UTC()
	if d.Pending() {
		if !now.Before(d.SetupExpires) {
			_ = db.Tx(func(tx *sql.Tx) error { return purgeExpired(tx, d.AccountID, now) })
			return Device{}, ErrNotFound
		}
		// Set up: the setup token goes for good.
		res, err := db.sql.Exec(`UPDATE devices SET setup_hash = NULL, setup_key = NULL, setup_expires = NULL, claim_hash = NULL WHERE id = ? AND token_hash = ?`, d.ID, Hash(token))
		if err != nil {
			return Device{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return Device{}, ErrNotFound // removed, or claimed again, meanwhile
		}
		d.SetupExpires = time.Time{}
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	p := db.pendingLocked(d.ID)
	p.lastSeen = now
	if app != "" {
		p.app = app
	}
	if host != "" {
		p.host = host
	}
	p.apply(&d)
	return d, nil
}

// RecordAction notes what a device just did, for the device list.
func (db *DB) RecordAction(deviceID, action string, chars int) {
	db.mu.Lock()
	defer db.mu.Unlock()
	p := db.pendingLocked(deviceID)
	p.action, p.chars, p.lastActionAt = action, chars, db.now().UTC()
}

func (db *DB) pendingLocked(id string) *activity {
	p := db.pending[id]
	if p == nil {
		p = &activity{}
		db.pending[id] = p
	}
	return p
}

// apply lays not-yet-written activity over a device read from the database.
func (p *activity) apply(d *Device) {
	if !p.lastSeen.IsZero() {
		d.LastSeen = p.lastSeen
	}
	if p.app != "" {
		d.App = p.app
	}
	if p.host != "" {
		d.Host = p.host
	}
	if !p.lastActionAt.IsZero() {
		d.LastAction, d.LastChars, d.LastActionAt = p.action, p.chars, p.lastActionAt
	}
}

// Flush writes devices' activity since the last time. (Activity of a device
// removed meanwhile changes nothing.)
func (db *DB) Flush() error {
	db.mu.Lock()
	batch := db.pending
	db.pending = map[string]*activity{}
	db.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	err := db.Tx(func(tx *sql.Tx) error {
		for id, p := range batch {
			_, err := tx.Exec(`UPDATE devices SET
				last_seen = coalesce(?, last_seen),
				app = coalesce(nullif(?, ''), app),
				host = coalesce(nullif(?, ''), host),
				last_action = CASE WHEN ? IS NULL THEN last_action ELSE ? END,
				last_chars = CASE WHEN ? IS NULL THEN last_chars ELSE ? END,
				last_action_at = coalesce(?, last_action_at)
				WHERE id = ?`,
				Millis(p.lastSeen), p.app, p.host,
				Millis(p.lastActionAt), p.action, Millis(p.lastActionAt), p.chars, Millis(p.lastActionAt), id)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		// Keep it for the next try, under anything newer.
		db.mu.Lock()
		for id, p := range batch {
			if _, newer := db.pending[id]; !newer {
				db.pending[id] = p
			}
		}
		db.mu.Unlock()
		return err
	}
	return nil
}

// Device returns one of an account's devices.
func (db *DB) Device(accountID, id string) (Device, error) {
	d, err := scanDevice(db.sql.QueryRow(`SELECT `+deviceColumns+` FROM devices WHERE id = ? AND account_id = ?`, id, accountID))
	if err != nil {
		return Device{}, err
	}
	db.mu.Lock()
	if p := db.pending[id]; p != nil {
		p.apply(&d)
	}
	db.mu.Unlock()
	return d, nil
}

// Devices returns an account's devices, oldest first.
func (db *DB) Devices(accountID string) ([]Device, error) {
	now := db.now()
	if err := db.Tx(func(tx *sql.Tx) error { return purgeExpired(tx, accountID, now) }); err != nil {
		return nil, err
	}
	rows, err := db.sql.Query(`SELECT `+deviceColumns+` FROM devices WHERE account_id = ? ORDER BY created, id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	db.mu.Lock()
	defer db.mu.Unlock()
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		if p := db.pending[d.ID]; p != nil {
			p.apply(&d)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RenameDevice changes the name of one of an account's devices.
func (db *DB) RenameDevice(accountID, id, name string) (Device, error) {
	res, err := db.sql.Exec(`UPDATE devices SET name = ? WHERE id = ? AND account_id = ?`, name, id, accountID)
	if err != nil {
		return Device{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Device{}, ErrNotFound
	}
	return db.Device(accountID, id)
}

// RemoveDevice revokes one of an account's devices; its token stops working
// at once.
func (db *DB) RemoveDevice(accountID, id string) error {
	res, err := db.sql.Exec(`DELETE FROM devices WHERE id = ? AND account_id = ?`, id, accountID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
