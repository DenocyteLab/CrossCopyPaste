package db

// Web sessions: a random cookie value, stored only as a SHA-256 hash, that
// stands for a signed-in account. Kept here (not in memory) so a restart or
// an update doesn't sign everyone out.
//
// There's one for each browser an account is signed in with, for the list in
// the web UI. A browser that stays signed in ("kept") has the sign-in key, and
// signs in again by itself when its session ends (ContinueSession). It may only
// while its row is here, so that signing it out from the list is for good.

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

const (
	SessionIdle = 12 * time.Hour      // a session unused this long ends
	SessionMax  = 7 * 24 * time.Hour  // and none lasts longer than this
	SessionKept = 90 * 24 * time.Hour // a browser that stays signed in, unused this long, has to sign in
	// MaxSessions is how many an account keeps; a new one ends the least
	// recently used beyond it.
	MaxSessions = 64
	// How often a session's last use is written, at most.
	sessionTouch = time.Minute
)

// Browser is what a session is in: Which tells an account's browsers apart (nil
// if it can't be told), Name is for people, like "Chrome on Windows".
type Browser struct {
	Which []byte
	Name  string
	Host  string // the address it signed in at, like "clips.example.com"
}

// Session is a browser that's signed in, for the list in the web UI.
type Session struct {
	ID       string
	Browser  string
	SignedIn time.Time
	LastSeen time.Time
	Current  bool
	Host     string
}

// CreateSession signs an account in and returns the session's cookie value. A
// session the account had in the same browser is over.
func (db *DB) CreateSession(accountID string, b Browser) (string, error) {
	token := RandomToken()
	now := db.now().UnixMilli()
	err := db.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM sessions WHERE account_id = ? AND which = ?`, accountID, b.Which); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM sessions WHERE account_id = ? AND hash IN
			(SELECT hash FROM sessions WHERE account_id = ? ORDER BY used DESC LIMIT -1 OFFSET ?)`,
			accountID, accountID, MaxSessions-1); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO sessions (hash, account_id, created, used, id, which, browser, host, signed_in, kept) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
			hash(token), accountID, now, now, sessionID(), b.Which, b.Name, b.Host, now)
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// ContinueSession gives a browser that signs in again by itself a new session,
// in place of the one it had. ErrNotFound if it was signed out, or unused for
// too long: then a person has to sign in.
func (db *DB) ContinueSession(accountID string, b Browser) (string, error) {
	if len(b.Which) == 0 {
		return "", ErrNotFound
	}
	token := RandomToken()
	now := db.now()
	res, err := db.sql.Exec(`UPDATE sessions SET hash = ?, created = ?, used = ?, browser = ?, host = ? WHERE account_id = ? AND which = ? AND `+sessionLives,
		append([]any{hash(token), now.UnixMilli(), now.UnixMilli(), b.Name, b.Host, accountID, b.Which}, sessionLivesAt(now)...)...)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return token, nil
}

// sessionLives is a browser that's still signed in: a session that hasn't
// ended, or that it may continue.
const sessionLives = `((kept = 1 AND used > ?) OR (used > ? AND created > ?))`

func sessionLivesAt(now time.Time) []any {
	return []any{now.Add(-SessionKept).UnixMilli(), now.Add(-SessionIdle).UnixMilli(), now.Add(-SessionMax).UnixMilli()}
}

func sessionID() string {
	b := make([]byte, 9)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Session returns the account a session cookie stands for, and keeps the
// session alive.
func (db *DB) Session(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	h := hash(token)
	var accountID string
	var created, used int64
	err := db.sql.QueryRow(`SELECT account_id, created, used FROM sessions WHERE hash = ?`, h).Scan(&accountID, &created, &used)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return "", false
	}
	now := db.now()
	if !now.Before(time.UnixMilli(used).Add(SessionIdle)) || !now.Before(time.UnixMilli(created).Add(SessionMax)) {
		return "", false // PruneSessions drops it, unless the browser may continue it
	}
	if now.Sub(time.UnixMilli(used)) >= sessionTouch {
		db.sql.Exec(`UPDATE sessions SET used = ? WHERE hash = ?`, now.UnixMilli(), h)
	}
	return accountID, true
}

// KeepSession notes that the browser stays signed in: it may continue the
// session when that has ended.
func (db *DB) KeepSession(token string) error {
	_, err := db.sql.Exec(`UPDATE sessions SET kept = 1 WHERE hash = ?`, hash(token))
	return err
}

// Sessions are the browsers an account is signed in with, the one with this
// cookie value first, then the last used.
func (db *DB) Sessions(accountID, token string) ([]Session, error) {
	rows, err := db.sql.Query(`SELECT id, browser, host, signed_in, used, hash = ? FROM sessions WHERE account_id = ? AND `+sessionLives+` ORDER BY hash = ? DESC, used DESC`,
		append(append([]any{hash(token), accountID}, sessionLivesAt(db.now())...), hash(token))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Session
	for rows.Next() {
		var s Session
		var signedIn, used int64
		if err := rows.Scan(&s.ID, &s.Browser, &s.Host, &signedIn, &used, &s.Current); err != nil {
			return nil, err
		}
		s.SignedIn, s.LastSeen = time.UnixMilli(signedIn).UTC(), time.UnixMilli(used).UTC()
		list = append(list, s)
	}
	return list, rows.Err()
}

// EndSession signs a session out.
func (db *DB) EndSession(token string) error {
	_, err := db.sql.Exec(`DELETE FROM sessions WHERE hash = ?`, hash(token))
	return err
}

// EndBrowser signs one of an account's browsers out, by its session's ID.
func (db *DB) EndBrowser(accountID, id string) error {
	_, err := db.sql.Exec(`DELETE FROM sessions WHERE account_id = ? AND id = ?`, accountID, id)
	return err
}

// EndOtherSessions signs an account out everywhere but in the browser with
// this cookie value.
func (db *DB) EndOtherSessions(accountID, token string) error {
	_, err := db.sql.Exec(`DELETE FROM sessions WHERE account_id = ? AND hash != ?`, accountID, hash(token))
	return err
}

// PruneSessions drops sessions that have ended, of every account.
func (db *DB) PruneSessions() error {
	_, err := db.sql.Exec(`DELETE FROM sessions WHERE NOT `+sessionLives, sessionLivesAt(db.now())...)
	return err
}
