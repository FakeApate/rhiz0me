package regclient

import (
	"testing"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/gen"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

// openTestStore opens an in-memory monitor-db for a test.
func openTestStore(t *testing.T) store.Store {
	t.Helper()
	s, err := store.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// rec builds a minimal provisioning record for tests.
func rec(id, onion, lifecycle string) model.NodeRecord {
	return model.NodeRecord{ProvisioningRecord: gen.ProvisioningRecord{
		ContractVersion: 1,
		ID:              gen.Uuid(id),
		OnionURL:        gen.OnionURL(onion),
		ControlPath:     "/" + id,
		ManifestSHA256:  gen.SHA256Hex("m-" + id),
		BinarySHA256:    gen.SHA256Hex("b-" + id),
		MintedAt:        gen.Rfc3339("2026-06-01T12:00:00Z"),
		Lifecycle:       gen.ProvisioningRecordLifecycle(lifecycle),
	}}
}
