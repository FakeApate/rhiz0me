package model

// Event is the monitor's durable audit/lifecycle record: nodes coming
// online/offline, revocations, build lifecycle, and config pushes. It is
// persisted to monitor.db (read via the monitor.v1 ListEvents RPC) and streamed live
// (WatchEvents). The type and its severity / type vocabulary live in model so the
// store (persistence), the hub (live fan-out), and the producers (prober, control
// channel) all share one definition.

import "encoding/json"

// Event severities.
const (
	SevInfo  = "info"
	SevWarn  = "warn"
	SevError = "error"
)

// Event types (contract section 4). NodeID may be empty for estate-wide events.
const (
	EvNodeOnline     = "node_online"
	EvNodeOffline    = "node_offline"
	EvNodeRevoked    = "node_revoked"
	EvBuildStarted   = "build_started"
	EvBuildSucceeded = "build_succeeded"
	EvBuildFailed    = "build_failed"
	EvConfigPushed   = "config_pushed"
	EvError          = "error"
)

// Event is one persisted audit/lifecycle record. ID is assigned by the store (the
// rowid), monotonic, and used as the pagination cursor. NodeID is "" (encoded as
// null) for estate-wide events. Data is an opaque JSON object of type-specific
// detail.
type Event struct {
	ID       int64           `json:"id"`
	Ts       string          `json:"ts"` // RFC 3339
	Type     string          `json:"type"`
	NodeID   string          `json:"node_id"` // "" -> null in JSON
	Severity string          `json:"severity"`
	Message  string          `json:"message"`
	Data     json.RawMessage `json:"data,omitempty"`
}

// MarshalJSON encodes an empty NodeID as JSON null (contract: "uuid-or-null").
func (e Event) MarshalJSON() ([]byte, error) {
	type alias Event // avoid recursion
	a := struct {
		alias
		NodeID *string `json:"node_id"`
	}{alias: alias(e)}
	if e.NodeID != "" {
		id := e.NodeID
		a.NodeID = &id
	}
	if len(e.Data) == 0 {
		a.Data = nil
	}
	return json.Marshal(a)
}

// DataJSON marshals an arbitrary value into the event Data field, returning nil on
// error (a malformed detail must not block the event).
func DataJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}
