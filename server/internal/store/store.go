// Package store is the server's saved state, in one SQLite file: accounts,
// the devices allowed to use them, web sessions, and the server's own key.
// What plugs into the server (Cross Copy Paste Cloud's accounts) adds tables
// of its own to the same file: each part of the schema has its own version
// (Part).
//
// Nothing here opens a clip: the sign-in key is a public key, the content key
// is wrapped (encrypted) with a key the server never sees, and tokens are
// kept only as SHA-256 hashes. Clips are never stored; they live in memory
// (internal/clips).
package store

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

	_ "modernc.org/sqlite"
)

// FileName is the database's name in the data directory. SQLite keeps two
// more files next to it while it runs (Files lists all three).
const FileName = "ccopy.db"

// Files are the database's files, for fixing their ownership.
var Files = []string{FileName, FileName + "-wal", FileName + "-shm"}

var (
	ErrNotFound     = errors.New("not found")
	ErrUnknownSetup = errors.New("unknown or expired setup code")
	// ErrClaimedElsewhere: a setup code that another app claimed first.
	ErrClaimedElsewhere = errors.New("setup code claimed by another app")
	ErrTooManyDevices   = errors.New("too many devices")
	ErrExists           = errors.New("already exists")
)

// DB is the open database.
type DB struct {
	sql *sql.DB
	now func() time.Time

	// Devices' last-seen times and actions change on almost every request,
	// so they're kept here and written every few seconds (Flush) instead.
	mu      sync.Mutex
	pending map[string]*activity // device ID -> what's not written yet
}

type activity struct {
	lastSeen     time.Time
	app, host    string
	action       string
	chars        int
	lastActionAt time.Time
}

// Part is one part of the schema: its name, and the steps that make and then
// change its tables, in order. Its version is how many steps it has; a
// database gets the steps it hasn't had yet. (Before the first release,
// there's one step per part, and a change to it means a new database.)
type Part struct {
	Name  string
	Steps []string
}

// Open opens (or creates) the database at path, with the core tables and
// those of parts. now is its clock (nil: the real one). A new file is the
// server's user's only.
func Open(path string, now func() time.Time, parts ...Part) (*DB, error) {
	return openFile(path, 0o600, now, parts)
}

// OpenShared is Open for a database that programs running as other users on
// the server share, through the file's group: a new file is the group's to
// read and write too (as the process's umask allows).
func OpenShared(path string, now func() time.Time, parts ...Part) (*DB, error) {
	return openFile(path, 0o660, now, parts)
}

func openFile(path string, mode os.FileMode, now func() time.Time, parts []Part) (*DB, error) {
	if now == nil {
		now = time.Now
	}
	// Make the file first, with its permissions; SQLite gives its other files
	// the same.
	if f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, mode); err != nil {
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
	// A few connections, kept: each one has its own cache, so a burst of
	// requests would otherwise need memory in proportion (requests wait for
	// one instead). Writes take turns anyway.
	s.SetMaxOpenConns(maxConns)
	s.SetMaxIdleConns(maxConns)
	db := &DB{sql: s, now: now, pending: map[string]*activity{}}
	if err := Migrate(s, append([]Part{core}, parts...)...); err != nil {
		s.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return db, nil
}

// maxConns is how many connections to the database are open at most.
const maxConns = 16

// Close writes what's pending and closes the database.
func (db *DB) Close() error {
	return errors.Join(db.Flush(), db.sql.Close())
}

// Migrate gives each part of a database's schema the steps it hasn't had. A
// part with more steps than this program knows was made by a newer one, and
// isn't touched. For this package's own database, and any other SQLite
// database that wants the same versioning.
func Migrate(db *sql.DB, parts ...Part) error {
	// Databases from before parts had a version in PRAGMA user_version, and
	// can't be brought up to date.
	var old int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&old); err != nil {
		return err
	}
	if old != 0 {
		return errors.New("an older version made it: start with a new database")
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_parts (
		name    TEXT PRIMARY KEY,
		version INTEGER NOT NULL
	) STRICT`); err != nil {
		return err
	}
	for _, p := range parts {
		var have int
		err := db.QueryRow(`SELECT version FROM schema_parts WHERE name = ?`, p.Name).Scan(&have)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if have > len(p.Steps) {
			return fmt.Errorf("a newer version made it (%s: version %d, this one knows %d)", p.Name, have, len(p.Steps))
		}
		for v := have; v < len(p.Steps); v++ {
			err := inTx(db, func(tx *sql.Tx) error {
				if _, err := tx.Exec(p.Steps[v]); err != nil {
					return err
				}
				_, err := tx.Exec(`INSERT INTO schema_parts (name, version) VALUES (?, ?)
					ON CONFLICT (name) DO UPDATE SET version = excluded.version`, p.Name, v+1)
				return err
			})
			if err != nil {
				return fmt.Errorf("%s, step %d: %w", p.Name, v+1, err)
			}
		}
	}
	return nil
}

// Versions are the parts' versions in the database, by name.
func (db *DB) Versions() (map[string]int, error) {
	rows, err := db.sql.Query(`SELECT name, version FROM schema_parts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var name string
		var v int
		if err := rows.Scan(&name, &v); err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, rows.Err()
}

// CoreVersion is the version of the server's own part of the schema that
// this build makes: for a program that shares the database, to check it.
func CoreVersion() int { return len(core.Steps) }

// core is the server's own part of the schema.
var core = Part{Name: "core", Steps: []string{`
	CREATE TABLE accounts (
		id          TEXT PRIMARY KEY,    -- a UUID
		kdf         TEXT NOT NULL,       -- JSON: how clients make the unlock key (docs/protocol.md)
		login_key   BLOB NOT NULL,       -- the Ed25519 public sign-in key
		wrapped_key BLOB NOT NULL,       -- the content key, wrapped
		created     INTEGER NOT NULL,    -- Unix milliseconds, like every time here
		reports     INTEGER NOT NULL DEFAULT 1 -- 1: its apps send problem reports
	) STRICT;

	CREATE TABLE devices (
		id             TEXT PRIMARY KEY,
		account_id     TEXT NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
		name           TEXT NOT NULL,
		token_hash     BLOB UNIQUE,           -- its own token's; NULL until it claims one
		setup_hash     BLOB UNIQUE,           -- its setup code's token's, until setup completes
		setup_key      BLOB,                  -- the content key, wrapped with its setup code's secret, until setup completes
		setup_expires  INTEGER,               -- set until it first uses its own token
		claim_hash     BLOB,                  -- of the value the first claim sent: later claims must send it too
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
		key        BLOB,                      -- then: the public half of the browser's own key, which signs it in again
		created    INTEGER NOT NULL,
		used       INTEGER NOT NULL,
		host       TEXT NOT NULL DEFAULT ''   -- the address it signed in at, like "clips.example.com"
	) STRICT;
	CREATE INDEX sessions_by_account ON sessions (account_id);
	CREATE UNIQUE INDEX sessions_by_id ON sessions (account_id, id);
	CREATE UNIQUE INDEX sessions_by_browser ON sessions (account_id, which) WHERE which IS NOT NULL;

	-- Wrong sign-in tries at an account in the last day, where a restart can't
	-- lose them (failures.go). Accounts that exist only: no addresses.
	CREATE TABLE login_failures (
		account_id TEXT PRIMARY KEY REFERENCES accounts (id) ON DELETE CASCADE,
		n          INTEGER NOT NULL,
		since      INTEGER NOT NULL
	) STRICT;

	-- The server's own key: one row (ServerKey).
	CREATE TABLE server_key (
		id  INTEGER PRIMARY KEY CHECK (id = 1),
		key BLOB NOT NULL
	) STRICT;
`}}

// SQL is the database itself, for the tables of a part outside this package.
func (db *DB) SQL() *sql.DB { return db.sql }

// Now is the database's clock.
func (db *DB) Now() time.Time { return db.now() }

// Tx runs fn in a write transaction.
func (db *DB) Tx(fn func(*sql.Tx) error) error { return inTx(db.sql, fn) }

func inTx(db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ServerKey is a random 32-byte key the server makes once and keeps, for
// what it scrambles or signs (an HMAC): which phone a device is, which
// browser a session is in, and what plugs in needs.
func (db *DB) ServerKey() ([]byte, error) {
	if _, err := db.sql.Exec(`INSERT INTO server_key (id, key) VALUES (1, ?) ON CONFLICT DO NOTHING`, randomBytes(32)); err != nil {
		return nil, err
	}
	var key []byte
	err := db.sql.QueryRow(`SELECT key FROM server_key WHERE id = 1`).Scan(&key)
	return key, err
}

// Millis and FromMillis convert times to and from Unix milliseconds, as they're
// stored; the zero time is NULL.
func Millis(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

func FromMillis(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.UnixMilli(v.Int64).UTC()
}

// Hash is a token as it's stored: its SHA-256.
func Hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// RandomToken is 32 random bytes as unpadded base64url.
func RandomToken() string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(32))
}

// RandomHex is n random bytes in hex.
func RandomHex(n int) string {
	return hex.EncodeToString(randomBytes(n))
}

// NewUUID is a random (version 4) UUID.
func NewUUID() string {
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

// OneRow is ErrNotFound if an update or delete changed no row.
func OneRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
