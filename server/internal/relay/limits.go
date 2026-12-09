package relay

// Plans and limits (docs/protocol.md): what an account may do, as the kind of
// account says (Accounts.Plan).

import (
	"math"
	"net/http"

	"crosscopypaste/server/internal/httpapi"
)

// Limits are sent to devices and the web UI, so they can say what the limit
// is before sending.
type Limits struct {
	ClipBytes int64 `json:"clipBytes"`
	Devices   int   `json:"devices,omitempty"` // absent: no limit
}

// Plan is what an account may do: its plan's name, its limits, and what to
// say when it has as many devices as it may.
type Plan struct {
	Name string
	Limits
	// Full says the account has as many devices as the plan allows, like
	// "the free plan allows 3 devices: remove one first, or upgrade to Premium".
	Full string
}

// deviceLimit is how many devices AddDevice allows (0 means no limit).
func deviceLimit(n int) int {
	if n == 0 {
		return math.MaxInt32
	}
	return n
}

// tooManyDevices answers 403 for one device too many, {"error", "plan",
// "limit"}, with the devices that fill the plan when the caller may see them.
func (s *Server) tooManyDevices(w http.ResponseWriter, p Plan, devices []DeviceJSON) {
	out := map[string]any{"error": p.Full, "plan": p.Name, "limit": p.Devices}
	if devices != nil {
		out["devices"] = devices
	}
	httpapi.WriteJSON(w, http.StatusForbidden, out)
}
