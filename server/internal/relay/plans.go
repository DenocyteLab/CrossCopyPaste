package relay

import (
	"fmt"
	"math"
	"net/http"

	"crosscopypaste/server/internal/db"
)

// Plans and limits (docs/protocol.md): what an account may do. A
// self-hosted server's one account has the "self-hosted" plan: by default the
// same as premium on the Cloud (1 MiB clips, 24 devices), changed with
// CCOPY_MAX_BYTES and CCOPY_MAX_DEVICES.

// limits is sent to devices and the web UI, so they can say what the limit
// is before sending.
type limits struct {
	ClipBytes int64 `json:"clipBytes"`
	Devices   int   `json:"devices,omitempty"` // absent: no limit
}

// mode is the kind of server: "self-hosted" or "cloud".
func (s *Server) mode() string {
	if s.cloud {
		return "cloud"
	}
	return "self-hosted"
}

// plan is an account's plan and its limits: on the Cloud, settings that can
// change while the server runs (db.Plan).
func (s *Server) plan(accountID string) (string, limits) {
	if !s.cloud {
		return "self-hosted", limits{ClipBytes: s.maxBytes, Devices: s.maxDevices}
	}
	name := db.PlanFree
	if a, err := s.db.Account(accountID); err == nil {
		name = a.Plan
	}
	p, err := s.db.Plan(name)
	if err != nil {
		s.logf("error: the %s plan: %v", name, err)
		return name, limits{ClipBytes: 16 << 10, Devices: 1} // the least, until it's fixed
	}
	return name, limits{ClipBytes: p.ClipBytes, Devices: p.Devices}
}

// deviceLimit is how many devices AddDevice allows (0 means no limit).
func deviceLimit(n int) int {
	if n == 0 {
		return math.MaxInt32
	}
	return n
}

// tooManyDevices answers when an account already has as many devices as its
// plan allows: 403 with {"error", "limit"}.
func (s *Server) tooManyDevices(w http.ResponseWriter, plan string, limit int) {
	s.tooManyDevicesList(w, plan, limit, nil)
}

// tooManyDevicesList answers 403 for one device too many, with the devices
// that fill the plan when the caller may see them.
func (s *Server) tooManyDevicesList(w http.ResponseWriter, plan string, limit int, devices []deviceJSON) {
	var msg string
	switch plan {
	case db.PlanFree:
		msg = fmt.Sprintf("the free plan allows %d devices: remove one first, or upgrade to Premium", limit)
	case db.PlanPremium:
		msg = fmt.Sprintf("Premium allows %d devices: remove one first", limit)
	default:
		msg = fmt.Sprintf("this server allows %d devices (CCOPY_MAX_DEVICES): remove one first", limit)
	}
	out := map[string]any{"error": msg, "plan": plan, "limit": limit}
	if devices != nil {
		out["devices"] = devices
	}
	writeJSON(w, http.StatusForbidden, out)
}

// premium is what the Cloud's Premium plan gives, for the apps and the
// Upgrade dialog.
func (s *Server) premium() (limits, bool) {
	p, err := s.db.Plan(db.PlanPremium)
	if err != nil {
		return limits{}, false
	}
	return limits{ClipBytes: p.ClipBytes, Devices: p.Devices}, true
}

// Plan returns a Cloud plan's current settings, for the website: its clip
// size in bytes and how many devices it allows (0: no limit).
func (s *Server) Plan(name string) (clipBytes int64, devices int, err error) {
	p, err := s.db.Plan(name)
	if err != nil {
		return 0, 0, err
	}
	return p.ClipBytes, p.Devices, nil
}
