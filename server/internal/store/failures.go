package store

import (
	"database/sql"
	"time"
)

// FailuresWindow is how long wrong sign-in tries at an account count.
const FailuresWindow = 24 * time.Hour

// AccountFailures are the wrong sign-in tries at one account since a time.
type AccountFailures struct {
	Account string
	N       int
	Since   time.Time
}

// AddLoginFailure counts a wrong sign-in try at an account, if it exists, and
// returns the count: the database keeps it across restarts.
func (db *DB) AddLoginFailure(accountID string) (AccountFailures, error) {
	now := db.now()
	var n int
	var since int64
	err := db.sql.QueryRow(`INSERT INTO login_failures (account_id, n, since)
		SELECT ?, 1, ? WHERE EXISTS (SELECT 1 FROM accounts WHERE id = ?)
		ON CONFLICT (account_id) DO UPDATE SET
			n = CASE WHEN since <= ? THEN 1 ELSE n + 1 END,
			since = CASE WHEN since <= ? THEN excluded.since ELSE since END
		RETURNING n, since`,
		accountID, now.UnixMilli(), accountID, now.Add(-FailuresWindow).UnixMilli(), now.Add(-FailuresWindow).UnixMilli()).Scan(&n, &since)
	if err == sql.ErrNoRows {
		return AccountFailures{}, ErrNotFound
	} else if err != nil {
		return AccountFailures{}, err
	}
	return AccountFailures{accountID, n, time.UnixMilli(since)}, nil
}

// LoginFailures are the counts still running, for the guard to start with.
func (db *DB) LoginFailures() ([]AccountFailures, error) {
	rows, err := db.sql.Query(`SELECT account_id, n, since FROM login_failures WHERE since > ?`, db.now().Add(-FailuresWindow).UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []AccountFailures
	for rows.Next() {
		var f AccountFailures
		var since int64
		if err := rows.Scan(&f.Account, &f.N, &since); err != nil {
			return nil, err
		}
		f.Since = time.UnixMilli(since)
		list = append(list, f)
	}
	return list, rows.Err()
}

// PruneLoginFailures drops the counts that ran out.
func (db *DB) PruneLoginFailures() error {
	_, err := db.sql.Exec(`DELETE FROM login_failures WHERE since <= ?`, db.now().Add(-FailuresWindow).UnixMilli())
	return err
}
