package model

import (
	"encoding/json"
	"testing"
)

// An estate-wide event (empty NodeID) must serialize node_id as JSON null.
func TestEventNodeIDNullJSON(t *testing.T) {
	ev := Event{ID: 1, Ts: "t", Type: EvError, Severity: SevError, Message: "boom"}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(raw, &m)
	if v, ok := m["node_id"]; !ok || v != nil {
		t.Fatalf("empty node_id should be null, got %v (present=%v)", v, ok)
	}

	withID := Event{ID: 2, Type: EvNodeOnline, NodeID: "n1"}
	raw, _ = json.Marshal(withID)
	json.Unmarshal(raw, &m)
	if m["node_id"] != "n1" {
		t.Fatalf("node_id should round-trip, got %v", m["node_id"])
	}
}
