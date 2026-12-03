package db

// Promo codes (Cross Copy Paste Cloud): each takes a percentage off Premium,
// for one account, once. Who used a code and when stays with the code; if
// that account is deleted, only when.

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrBadPromo is a code that doesn't exist, was used, or expired.
	ErrBadPromo = errors.New("no such promo code, or it was used or has expired")
	// ErrPromoNotFree is a code for less than the whole price.
	ErrPromoNotFree = errors.New("the promo code doesn't cover the whole price")
	// ErrAlreadyPremium is an account that has Premium already.
	ErrAlreadyPremium = errors.New("the account already has Premium")
)

// Promo is a promo code.
type Promo struct {
	Code      string // like CCOPY-7K4M-Q2XP-9DHT
	Percent   int    // how much it takes off, 1 to 100
	Note      string
	Created   time.Time
	Expires   time.Time // zero: never
	Used      time.Time // zero: not yet
	AccountID string    // who used it ("" if nobody, or the account is gone)
	Email     string    // that account's address
}

const (
	promoPrefix = "CCOPY"
	// promoChars leaves out 0, O, 1, I and L, which look alike. Twelve of
	// them are 59 bits, so a code can't be guessed.
	promoChars = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	promoSize  = 12
)

// CleanPromo tidies a code as someone typed it: any case, with or without
// the dashes and the CCOPY at the front. "" means it can't be a code.
func CleanPromo(s string) string {
	if len(s) > 100 {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '–' || r == '—' || r == ' ':
			return -1
		}
		return '?'
	}, s)
	s = strings.TrimPrefix(s, promoPrefix)
	if len(s) != promoSize || strings.Trim(s, promoChars) != "" {
		return ""
	}
	return promoPrefix + "-" + s[:4] + "-" + s[4:8] + "-" + s[8:]
}

func newPromoCode() string {
	out := make([]byte, 0, promoSize)
	for len(out) < promoSize {
		for _, b := range randomBytes(2 * promoSize) {
			// The largest multiple of the alphabet's size, so no character is likelier.
			if int(b) < 256-256%len(promoChars) && len(out) < promoSize {
				out = append(out, promoChars[int(b)%len(promoChars)])
			}
		}
	}
	return CleanPromo(string(out))
}

// AddPromo makes a new code.
func (db *DB) AddPromo(percent int, expires time.Time, note string) (Promo, error) {
	now := time.UnixMilli(db.now().UnixMilli()).UTC()
	switch {
	case percent < 1 || percent > 100:
		return Promo{}, fmt.Errorf("%w: a promo code takes 1 to 100 percent off", ErrBadValue)
	case !expires.IsZero() && !expires.After(now):
		return Promo{}, fmt.Errorf("%w: that end date has passed", ErrBadValue)
	}
	p := Promo{Code: newPromoCode(), Percent: percent, Note: note, Created: now, Expires: expires}
	_, err := db.sql.Exec(`INSERT INTO promo_codes (code, percent, note, created, expires) VALUES (?, ?, ?, ?, ?)`,
		p.Code, p.Percent, p.Note, ms(p.Created), ms(p.Expires))
	return p, err
}

const promoColumns = `p.code, p.percent, p.note, p.created, p.expires, p.used, coalesce(p.account_id, ''), coalesce(a.email, '')`

func scanPromo(row interface{ Scan(...any) error }) (Promo, error) {
	var p Promo
	var created, expires, used sql.NullInt64
	err := row.Scan(&p.Code, &p.Percent, &p.Note, &created, &expires, &used, &p.AccountID, &p.Email)
	if errors.Is(err, sql.ErrNoRows) {
		return Promo{}, ErrNotFound
	}
	p.Created, p.Expires, p.Used = fromMs(created), fromMs(expires), fromMs(used)
	return p, err
}

// Promos returns every code, newest first, for the admin portal.
func (db *DB) Promos() ([]Promo, error) {
	rows, err := db.sql.Query(`SELECT ` + promoColumns + ` FROM promo_codes p LEFT JOIN accounts a ON a.id = p.account_id ORDER BY p.created DESC, p.code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Promo{}
	for rows.Next() {
		p, err := scanPromo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Promo returns a code that can still be used (ErrBadPromo otherwise).
func (db *DB) Promo(code string) (Promo, error) {
	return db.usablePromo(db.sql.QueryRow, code)
}

func (db *DB) usablePromo(query func(string, ...any) *sql.Row, code string) (Promo, error) {
	p, err := scanPromo(query(`SELECT `+promoColumns+` FROM promo_codes p LEFT JOIN accounts a ON a.id = p.account_id WHERE p.code = ?`, code))
	if errors.Is(err, ErrNotFound) {
		return Promo{}, ErrBadPromo
	}
	if err != nil {
		return Promo{}, err
	}
	if !p.Used.IsZero() || (!p.Expires.IsZero() && !db.now().Before(p.Expires)) {
		return Promo{}, ErrBadPromo
	}
	return p, nil
}

// UsePromo gives an account Premium for a code that covers the whole price,
// and records which account used it and when.
func (db *DB) UsePromo(code, accountID string) error {
	return db.tx(func(tx *sql.Tx) error {
		var plan string
		err := tx.QueryRow(`SELECT plan FROM accounts WHERE id = ?`, accountID).Scan(&plan)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return err
		case plan == PlanPremium:
			return ErrAlreadyPremium // before the code, so it isn't wasted
		}
		p, err := db.usablePromo(tx.QueryRow, code)
		if err != nil {
			return err
		}
		if p.Percent != 100 {
			return ErrPromoNotFree
		}
		if _, err := tx.Exec(`UPDATE promo_codes SET used = ?, account_id = ? WHERE code = ?`, ms(db.now()), accountID, p.Code); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE accounts SET plan = ? WHERE id = ?`, PlanPremium, accountID)
		return err
	})
}

// RemovePromo cancels a code nobody has used (ErrNotFound otherwise).
func (db *DB) RemovePromo(code string) error {
	res, err := db.sql.Exec(`DELETE FROM promo_codes WHERE code = ? AND used IS NULL`, code)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
