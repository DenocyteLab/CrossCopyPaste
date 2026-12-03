package db

// Plans: what each Cross Copy Paste Cloud plan allows. They're settings, not
// constants: kept in the database (with the defaults in the migration that
// made the table), so an admin can change them, from the admin portal,
// without a new version of the server. Clients always use the limits the
// server sends them.

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"
)

// The plans every Cloud account is on one of.
const (
	PlanFree    = "free"
	PlanPremium = "premium"
)

// MaxClipBytes is the most any plan may allow: a clip is read into memory
// whole.
const MaxClipBytes = 16 << 20

// Plan is what a plan allows.
type Plan struct {
	Name      string
	ClipBytes int64 // the largest clip, in bytes of text
	Devices   int   // how many devices an account may have; 0 = no limit
}

// plansCache keeps the plans in memory: they're read on most requests and
// change rarely. SetPlan refreshes it; a change made straight in the
// database shows within planCacheTTL.
type plansCache struct {
	mu     sync.Mutex
	plans  map[string]Plan
	loaded time.Time
}

const planCacheTTL = time.Minute

// Plan returns what a plan allows (ErrNotFound for no such plan).
func (db *DB) Plan(name string) (Plan, error) {
	plans, err := db.cachedPlans()
	if err != nil {
		return Plan{}, err
	}
	p, ok := plans[name]
	if !ok {
		return Plan{}, ErrNotFound
	}
	return p, nil
}

// Plans returns every plan, for the admin portal.
func (db *DB) Plans() ([]Plan, error) {
	plans, err := db.cachedPlans()
	if err != nil {
		return nil, err
	}
	out := []Plan{}
	for _, name := range []string{PlanFree, PlanPremium} {
		if p, ok := plans[name]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// SetPlan changes what a plan allows. Accounts follow it at once: their next
// clip and new device are checked against it. Devices an account already has
// over a lower limit keep working; it just can't add more.
func (db *DB) SetPlan(p Plan) error {
	switch {
	case p.ClipBytes < 1 || p.ClipBytes > MaxClipBytes:
		return fmt.Errorf("%w: the clip limit must be between 1 and %d bytes", ErrBadValue, MaxClipBytes)
	case p.Devices < 0:
		return fmt.Errorf("%w: the device limit can't be negative (0 means no limit)", ErrBadValue)
	}
	res, err := db.sql.Exec(`UPDATE plans SET clip_bytes = ?, devices = ? WHERE name = ?`, p.ClipBytes, p.Devices, p.Name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	db.plans.mu.Lock()
	db.plans.plans = nil // read again next time
	db.plans.mu.Unlock()
	return nil
}

// ErrBadValue means a setting is out of range.
var ErrBadValue = errors.New("not allowed")

func (db *DB) cachedPlans() (map[string]Plan, error) {
	c := &db.plans
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.plans != nil && db.now().Sub(c.loaded) < planCacheTTL {
		return c.plans, nil
	}
	rows, err := db.sql.Query(`SELECT name, clip_bytes, devices FROM plans`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	plans := map[string]Plan{}
	for rows.Next() {
		var p Plan
		if err := rows.Scan(&p.Name, &p.ClipBytes, &p.Devices); err != nil {
			return nil, err
		}
		plans[p.Name] = p
	}
	if err := rows.Err(); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	c.plans, c.loaded = plans, db.now()
	return plans, nil
}
