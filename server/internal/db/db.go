// Package db is the server's saved state, in one SQLite file: accounts, the
// devices allowed to use them, and web sessions. A self-hosted server has
// one account; Cross Copy Paste Cloud has one per person.
//
// Nothing here opens a clip: the sign-in key is a public key, the content key
// is wrapped (encrypted) with a key the server never sees, and tokens are
// kept only as SHA-256 hashes. Clips are never stored here; they live in
// memory. (The server's own key is here: settings.go.)
package db

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite" // the "sqlite" driver: pure Go, no cgo
)

// FileName is the database's name in the data directory. SQLite keeps two
// more files next to it while it runs (Files lists all three).
const FileName = "ccopy.db"

// Files are the database's files, for fixing their ownership.
var Files = []string{FileName, FileName + "-wal", FileName + "-shm"}

var (
	ErrNotFound       = errors.New("not found")
	ErrUnknownSetup   = errors.New("unknown or expired setup code")
	ErrTooManyDevices = errors.New("too many devices")
	ErrExists         = errors.New("already exists")
	ErrSuspended      = errors.New("the account is suspended")
)

// DB is the open database.
type DB struct {
	sql *sql.DB
	now func() time.Time

	// Devices' last-seen times and actions change on almost every request,
	// so they're kept here and written every few seconds (Flush) instead.
	mu      sync.Mutex
	pending map[string]*activity // device ID -> what's not written yet

	plans plansCache
}

type activity struct {
	lastSeen     time.Time
	app, host    string
	action       string
	chars        int
	lastActionAt time.Time
}

// Open opens (or creates) the database at path and brings its tables up to
// date.
func Open(path string, now func() time.Time) (*DB, error) {
	// Make the file first, so only the server's user can read it; SQLite
	// gives its other files the same permissions.
	if f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600); err != nil {
		return nil, fmt.Errorf("cannot open %s: %w", path, err)
	} else {
		f.Close()
	}
	dsn := "file:" + filepath.ToSlash(path) + "?_txlock=immediate" +
		"&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)"
	s, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db := &DB{sql: s, now: now, pending: map[string]*activity{}}
	if err := db.migrate(); err != nil {
		s.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return db, nil
}

// Close writes what's pending and closes the database.
func (db *DB) Close() error {
	return errors.Join(db.Flush(), db.sql.Close())
}

// migrations are the schema's versions, in order; PRAGMA user_version says
// how many have been applied. Once there are databases to keep, only ever add
// to the end.
var migrations = []string{
	`CREATE TABLE accounts (
		id               TEXT PRIMARY KEY,    -- a UUID
		email            TEXT UNIQUE,         -- NULL for a self-hosted server's account
		kdf              TEXT NOT NULL,       -- JSON: how clients make the unlock key (docs/protocol.md)
		login_key        BLOB NOT NULL,       -- the Ed25519 public sign-in key
		wrapped_key      BLOB NOT NULL,       -- the content key, wrapped
		plan             TEXT NOT NULL DEFAULT 'free',
		created          INTEGER NOT NULL,    -- Unix milliseconds, like every time here
		password_changed INTEGER              -- Cloud: for the account page
	) STRICT;

	CREATE TABLE devices (
		id             TEXT PRIMARY KEY,
		account_id     TEXT NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
		name           TEXT NOT NULL,
		token_hash     BLOB UNIQUE,           -- its own token's; NULL until it claims one
		setup_hash     BLOB UNIQUE,           -- its setup code's token's, until setup completes
		setup_key      BLOB,                  -- the content key, wrapped with its setup code's secret, until setup completes
		setup_expires  INTEGER,               -- set until it first uses its own token
		install        BLOB,                  -- which phone it is, scrambled with the server's key for this account only; NULL if the app doesn't say
		app            TEXT NOT NULL DEFAULT '',
		host           TEXT NOT NULL DEFAULT '',
		created        INTEGER NOT NULL,
		last_seen      INTEGER,
		last_action    TEXT NOT NULL DEFAULT '',
		last_chars     INTEGER NOT NULL DEFAULT 0,
		last_action_at INTEGER
	) STRICT;
	CREATE INDEX devices_by_account ON devices (account_id);
	CREATE UNIQUE INDEX devices_by_install ON devices (account_id, install) WHERE install IS NOT NULL;

	-- The browsers an account is signed in with (sessions.go).
	CREATE TABLE sessions (
		hash       BLOB PRIMARY KEY,          -- of the cookie's value
		account_id TEXT NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
		id         TEXT NOT NULL,             -- random, for the list
		which      BLOB,                      -- which browser: its cookie, scrambled for this account; NULL if unknown
		browser    TEXT NOT NULL,             -- "Chrome on Windows"
		signed_in  INTEGER NOT NULL,          -- when a person did
		kept       INTEGER NOT NULL,          -- 1: it stays signed in
		created    INTEGER NOT NULL,
		used       INTEGER NOT NULL
	) STRICT;
	CREATE INDEX sessions_by_account ON sessions (account_id);
	CREATE UNIQUE INDEX sessions_by_id ON sessions (account_id, id);
	CREATE UNIQUE INDEX sessions_by_browser ON sessions (account_id, which) WHERE which IS NOT NULL;

	-- The server's own settings (settings.go).
	CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value BLOB NOT NULL
	) STRICT;

	-- The rest is for Cross Copy Paste Cloud.

	-- What each plan allows: settings that can change (plans.go).
	CREATE TABLE plans (
		name       TEXT PRIMARY KEY,
		clip_bytes INTEGER NOT NULL CHECK (clip_bytes BETWEEN 1 AND 16777216),
		devices    INTEGER NOT NULL CHECK (devices >= 0) -- 0 = no limit
	) STRICT;
	INSERT INTO plans (name, clip_bytes, devices) VALUES
		('free', 16384, 3),        -- 16 KiB clips, 3 devices
		('premium', 1048576, 24);  -- 1 MiB clips, 24 devices

	-- One-time codes sent by email, and wrong guesses, which a new code doesn't forget (cloud.go).
	CREATE TABLE email_codes (
		email     TEXT NOT NULL,
		purpose   TEXT NOT NULL,              -- "signup" or "reset"
		code_hash BLOB NOT NULL,              -- an HMAC of the code, never the code
		expires   INTEGER NOT NULL,
		tries     INTEGER NOT NULL DEFAULT 0, -- wrong guesses so far
		PRIMARY KEY (email, purpose)
	) STRICT;
	CREATE TABLE code_guesses (
		email   TEXT NOT NULL,
		purpose TEXT NOT NULL,
		wrong   INTEGER NOT NULL,
		since   INTEGER NOT NULL,             -- when counting began
		PRIMARY KEY (email, purpose)
	) STRICT;

	CREATE TABLE passkeys (
		id            TEXT PRIMARY KEY,
		account_id    TEXT NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
		credential_id BLOB NOT NULL UNIQUE,
		public_key    BLOB NOT NULL,          -- a COSE_Key
		sign_count    INTEGER NOT NULL DEFAULT 0,
		aaguid        BLOB NOT NULL,          -- what kind of authenticator, if it says
		backup        INTEGER NOT NULL,       -- 1 if it's synced (backup eligible)
		transports    TEXT NOT NULL DEFAULT '', -- comma-separated hints for browsers
		name          TEXT NOT NULL,
		wrapped_key   BLOB,                   -- the content key, wrapped with this passkey's PRF; NULL without PRF
		created       INTEGER NOT NULL,
		last_used     INTEGER
	) STRICT;
	CREATE INDEX passkeys_by_account ON passkeys (account_id);

	-- Browsers a passkey without PRF can unlock in (browsers.go).
	CREATE TABLE browsers (
		passkey_id  TEXT NOT NULL REFERENCES passkeys (id) ON DELETE CASCADE,
		id          BLOB NOT NULL,            -- what the browser calls itself, random
		wrapped_key BLOB NOT NULL,            -- the content key, wrapped with a key only that browser has
		used        INTEGER NOT NULL,         -- when it was made, or last handed out
		PRIMARY KEY (passkey_id, id)
	) STRICT;

	-- Promo codes for Premium (promos.go).
	CREATE TABLE promo_codes (
		code       TEXT PRIMARY KEY,          -- as it's shown: CCOPY-XXXX-XXXX-XXXX
		percent    INTEGER NOT NULL CHECK (percent BETWEEN 1 AND 100), -- how much it takes off
		note       TEXT NOT NULL DEFAULT '',  -- who or what it's for
		created    INTEGER NOT NULL,
		expires    INTEGER,                   -- NULL: never
		used       INTEGER,                   -- when it was used; NULL: not yet
		account_id TEXT REFERENCES accounts (id) ON DELETE SET NULL -- which account used it
	) STRICT;
	CREATE INDEX promo_codes_by_account ON promo_codes (account_id);`,

	// 0.3.1: the address each browser signed in at, like "clips.example.com".
	`ALTER TABLE sessions ADD COLUMN host TEXT NOT NULL DEFAULT '';`,

	// 0.3.1: suspended accounts, and addresses that can't sign up again
	// (suspend.go).
	`ALTER TABLE accounts ADD COLUMN suspended INTEGER; -- when; NULL: it isn't
	CREATE TABLE barred (
		hash    BLOB PRIMARY KEY,             -- an HMAC of the address, never the address
		created INTEGER NOT NULL
	) STRICT;`,

	// 0.3.1: people changing their account's email address (email.go).
	`ALTER TABLE accounts ADD COLUMN email_changed INTEGER; -- when its owner last did
	CREATE TABLE email_changes (
		account_id TEXT PRIMARY KEY REFERENCES accounts (id) ON DELETE CASCADE, -- one at a time
		new_email  TEXT NOT NULL,
		token_hash BLOB NOT NULL UNIQUE,       -- of the link's token
		expires    INTEGER NOT NULL
	) STRICT;`,
}

func (db *DB) migrate() error {
	var have int
	if err := db.sql.QueryRow(`PRAGMA user_version`).Scan(&have); err != nil {
		return err
	}
	if have > len(migrations) {
		return fmt.Errorf("another version of the server wrote it (schema %d, this one knows %d)", have, len(migrations))
	}
	for v := have; v < len(migrations); v++ {
		tx, err := db.sql.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("updating the schema to version %d: %w", v+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// tx runs fn in a write transaction.
func (db *DB) tx(fn func(*sql.Tx) error) error {
	tx, err := db.sql.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ms and fromMs convert times to and from Unix milliseconds; the zero time
// is NULL.
func ms(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

func fromMs(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.UnixMilli(v.Int64).UTC()
}

func hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// RandomToken is 32 random bytes as unpadded base64url.
func RandomToken() string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(32))
}

func randomHex(n int) string {
	return hex.EncodeToString(randomBytes(n))
}

// newUUID is a random (version 4) UUID.
func newUUID() string {
	b := randomBytes(16)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return b
}
