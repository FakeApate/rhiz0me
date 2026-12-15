package model

// Wire-conformance tests for the hand-maintained JSON-over-Tor contract. The Rust
// node has the mirror tests in node/src/main_tests.rs; together they pin both ends
// of contracts/node-protocol/messages.schema.json to the same key sets.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type schemaDef struct {
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
}

type schemaDoc struct {
	Defs map[string]schemaDef `json:"$defs"`
}

func loadSchema(t *testing.T) schemaDoc {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "contracts", "node-protocol", "messages.schema.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var doc schemaDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	return doc
}

func emittedKeys(t *testing.T, v any) map[string]bool {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("marshal is not an object: %v", err)
	}
	out := make(map[string]bool, len(obj))
	for k := range obj {
		out[k] = true
	}
	return out
}

func assertShape(t *testing.T, defName, label string, v any) {
	t.Helper()
	doc := loadSchema(t)
	def, ok := doc.Defs[defName]
	if !ok {
		t.Fatalf("schema has no $defs.%s", defName)
	}
	got := emittedKeys(t, v)
	for k := range got {
		if _, ok := def.Properties[k]; !ok {
			t.Errorf("%s emits %q, absent from the schema (schema is stale)", label, k)
		}
	}
	for k := range def.Properties {
		if !got[k] {
			t.Errorf("%s does not emit schema property %q (wire type is stale)", label, k)
		}
	}
	for _, k := range def.Required {
		if !got[k] {
			t.Errorf("%s does not emit required property %q", label, k)
		}
	}
}

func TestHealthPayloadMatchesSchema(t *testing.T) {
	assertShape(t, "HealthResponse", "HealthResponse", HealthPayload{
		NodeConfig: NodeConfig{
			Ports:     map[string]string{"8080": "127.0.0.1:3000"},
			Inventory: []string{"/etc/hostname"},
		},
		User:  "operator",
		Stats: &HostStats{},
	})
}

func TestHostStatsMatchesSchema(t *testing.T) {
	assertShape(t, "HostStats", "HostStats", HostStats{
		UptimeS: ptr[int64](1), CPUUsedPct: ptr(1.0), Load1: ptr(1.0), Load5: ptr(1.0), Load15: ptr(1.0),
		MemTotalBytes: ptr[uint64](1), MemUsedBytes: ptr[uint64](1),
		SwapTotalBytes: ptr[uint64](1), SwapUsedBytes: ptr[uint64](1),
		Temperatures: []Temperature{{}},
	})
	assertShape(t, "Temperature", "Temperature", Temperature{})
}

func TestHostInventoryMatchesSchema(t *testing.T) {
	board := HostBoard{Vendor: "x", Name: "x", Version: "x", Serial: "x"}
	disk := HostDisk{Kind: "ssd"}
	assertShape(t, "HostInventory", "HostInventory", HostInventory{
		MemTotalBytes: ptr[uint64](1), Disks: []HostDisk{disk}, Interfaces: []HostInterface{{}}})
	assertShape(t, "HostOs", "HostOS", HostOS{Name: "x", Version: "x", Kernel: "x", Arch: "x"})
	assertShape(t, "HostCpu", "HostCPU", HostCPU{Model: "x", Cores: ptr[uint64](1), Threads: ptr[uint64](1)})
	assertShape(t, "HostBoard", "HostBoard", board)
	assertShape(t, "HostDisk", "HostDisk", disk)
	assertShape(t, "HostInterface", "HostInterface", HostInterface{})
}

func TestNodeConfigMatchesSchema(t *testing.T) {
	assertShape(t, "NodeConfig", "NodeConfig", NodeConfig{
		Ports:     map[string]string{"8080": "127.0.0.1:3000"},
		Inventory: []string{"/etc/hostname"},
	})
}
