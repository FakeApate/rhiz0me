package store

import (
	"context"
	"os"
	"testing"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/gen"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/storetest"
)

// openTestStore opens a fresh in-memory SQLite monitor-db for a test.
// Postgres contract tests live in monitor/internal/store/internal/pg/pg_test.go
// where the unexported pgStore is accessible and the truncate helper can live in a
// _test.go file (never compiled into the production binary).
func openTestStore(t *testing.T) Store {
	t.Helper()
	if os.Getenv("RHIZ0ME_TEST_DB") != "" {
		t.Skip("Postgres contract tests run in package pg; set RHIZ0ME_TEST_DB there")
	}
	s, err := OpenStore(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestConfigRoundTrip(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	if _, ok, err := store.ConfigFor(ctx, "n1"); err != nil || ok {
		t.Fatalf("expected no config before record (ok=%v err=%v)", ok, err)
	}

	cfg := model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000", "9000": "127.0.0.1:9000"}}
	if err := store.RecordConfig(ctx, "n1", cfg); err != nil {
		t.Fatal(err)
	}
	// Upsert: a second record replaces the first.
	if err := store.RecordConfig(ctx, "n1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:4000"}}); err != nil {
		t.Fatal(err)
	}

	got, ok, err := store.ConfigFor(ctx, "n1")
	if err != nil || !ok {
		t.Fatalf("ConfigFor: ok=%v err=%v", ok, err)
	}
	if len(got.Ports) != 1 || got.Ports["8080"] != "127.0.0.1:4000" {
		t.Fatalf("got %+v, want the upserted single mapping", got)
	}

	all, err := store.LatestConfigs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if all["n1"].Ports["8080"] != "127.0.0.1:4000" {
		t.Fatalf("LatestConfigs = %+v", all)
	}
}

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

func TestUpsertInsertsAndUpdates(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if err := s.UpsertNodes(ctx, []model.NodeRecord{rec("a", "aaaa.onion", "active")}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetNode(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if got.OnionURL != "aaaa.onion" || got.SyncedAt == "" {
		t.Fatalf("unexpected record: %+v", got)
	}

	// Upsert the same id with a changed field -> update, not duplicate.
	if err := s.UpsertNodes(ctx, []model.NodeRecord{rec("a", "zzzz.onion", "active")}); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("got %d nodes, want 1 (upsert should not duplicate)", len(all))
	}
	if all[0].OnionURL != "zzzz.onion" {
		t.Errorf("onion not updated: %q", all[0].OnionURL)
	}
}

// The optional profile and arch fields must survive a mirror round-trip, so the
// gateway (and the SPA) see the arch the node was built for.
func TestUpsertRoundTripsProfileAndArch(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	r := rec("a", "aaaa.onion", "active")
	prof := gen.ProvisioningRecordProfileDebug
	arch := gen.ProvisioningRecordArchArmv6L
	r.Profile = &prof
	r.Arch = &arch
	if err := s.UpsertNodes(ctx, []model.NodeRecord{r}); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetNode(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if got.Profile == nil || *got.Profile != prof {
		t.Errorf("profile not round-tripped: %v", got.Profile)
	}
	if got.Arch == nil || *got.Arch != arch {
		t.Errorf("arch not round-tripped: %v", got.Arch)
	}
}

func TestUpsertEmptyIsNoop(t *testing.T) {
	s := openTestStore(t)
	if err := s.UpsertNodes(context.Background(), nil); err != nil {
		t.Fatalf("empty upsert should be a no-op, got %v", err)
	}
}

func TestGetNodeNotFound(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.GetNode(context.Background(), "nope"); err != ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestSyncResultAdvancesCursorOnSuccess(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if c, _ := s.Cursor(ctx); c != 0 {
		t.Fatalf("initial cursor = %d, want 0", c)
	}
	if err := s.SetSyncResult(ctx, 42, nil); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Cursor(ctx); c != 42 {
		t.Fatalf("cursor = %d, want 42", c)
	}
	st, _ := s.SyncStatus(ctx)
	if st.LastError != "" || st.LastSyncAt == "" {
		t.Fatalf("unexpected sync state after success: %+v", st)
	}
}

func TestHealthSamplesLatest(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, ok, err := s.LatestSample(ctx, "a"); ok || err != nil {
		t.Fatalf("no sample yet: ok=%v err=%v", ok, err)
	}

	s.RecordSample(ctx, model.HealthSample{NodeID: "a", CheckedAt: "t1", Reachable: false, RTTMs: 10, Detail: "500"})
	s.RecordSample(ctx, model.HealthSample{NodeID: "a", CheckedAt: "t2", Reachable: true, RTTMs: 20, Detail: "200 OK"})
	s.RecordSample(ctx, model.HealthSample{NodeID: "b", CheckedAt: "t3", Reachable: true, RTTMs: 5, Detail: "200 OK"})

	got, ok, err := s.LatestSample(ctx, "a")
	if err != nil || !ok {
		t.Fatalf("latest: ok=%v err=%v", ok, err)
	}
	if !got.Reachable || got.CheckedAt != "t2" || got.RTTMs != 20 {
		t.Fatalf("latest sample for a wrong: %+v", got)
	}

	all, err := s.LatestSamples(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || !all["a"].Reachable || all["a"].CheckedAt != "t2" || !all["b"].Reachable {
		t.Fatalf("latest-per-node wrong: %+v", all)
	}
}

func TestSyncResultKeepsCursorOnError(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	s.SetSyncResult(ctx, 42, nil)

	s.SetSyncResult(ctx, 99, context.DeadlineExceeded) // cursor must NOT advance
	if c, _ := s.Cursor(ctx); c != 42 {
		t.Fatalf("cursor advanced on error: %d, want 42", c)
	}
	st, _ := s.SyncStatus(ctx)
	if st.LastError == "" {
		t.Fatal("expected last_error to be recorded")
	}
}

// The shared contract suite also runs against SQLite (Postgres runs it in package pg).
// The store is fresh and in-memory, so no truncate is needed.
func TestSQLiteStoreContracts(t *testing.T) {
	storetest.RunContractTests(t, openTestStore(t), nil)
}
