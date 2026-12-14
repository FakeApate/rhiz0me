package model

// TelemetryEvent is one Reachability update, streamed by WatchTelemetry and used to
// build the initial snapshot.
type TelemetryEvent struct {
	ID           string `json:"id"`
	Reachability string `json:"Reachability"` // "reachable" | "unreachable" | "unknown"
	RTTMs        int64  `json:"rttMs"`
	CheckedAt    string `json:"checkedAt"`
}

// Reachability maps a probe result to the Reachability string the UI uses.
func Reachability(reachable bool) string {
	if reachable {
		return "reachable"
	}
	return "unreachable"
}
