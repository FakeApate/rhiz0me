// Package storetest provides a shared contract-test harness for the estate Store
// implementations. Both the facade package (package store) and the individual backend
// packages (pg, sqlite) import it from their _test.go files only; it must never be
// imported from production code.
//
// It intentionally does NOT import the store facade package so that backend packages
// (e.g. pg) can import it without creating an import cycle through store→pg.
package storetest

import (
	"context"
	"errors"
	"testing"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/gen"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// EstateStore is the subset of store.Store exercised by the contract tests. Both
// *pg.pgStore and *sqlite.sqliteStore satisfy it (they both implement store.Store,
// which is a superset of this interface). Keeping the interface local avoids importing
// the store facade package, which would create an import cycle when pg_test.go
// (package pg) imports storetest.
type EstateStore interface {
	Cursor(ctx context.Context) (int64, error)
	SyncStatus(ctx context.Context) (model.SyncState, error)
	SetSyncResult(ctx context.Context, cursor int64, syncErr error) error

	UpsertNodes(ctx context.Context, recs []model.NodeRecord) error
	ListNodes(ctx context.Context) ([]model.NodeRecord, error)
	GetNode(ctx context.Context, id string) (model.NodeRecord, error)
	DeleteNode(ctx context.Context, id string) error

	RecordSample(ctx context.Context, h model.HealthSample) error
	LatestSample(ctx context.Context, id string) (model.HealthSample, bool, error)
	LatestSamples(ctx context.Context) (map[string]model.HealthSample, error)
	RecordConfig(ctx context.Context, nodeID string, cfg model.NodeConfig) error
	ConfigFor(ctx context.Context, id string) (model.NodeConfig, bool, error)
	LatestConfigs(ctx context.Context) (map[string]model.NodeConfig, error)
	RecordSysInfo(ctx context.Context, nodeID string, si model.SysInfo) error
	LatestSysInfo(ctx context.Context) (map[string]model.SysInfo, error)
	SysInfoFor(ctx context.Context, id string) (model.SysInfo, bool, error)

	SetDesired(ctx context.Context, nodeID string, cfg model.NodeConfig) error
	DesiredConfig(ctx context.Context, id string) (model.DesiredConfig, bool, error)
	AllDesired(ctx context.Context) (map[string]model.DesiredConfig, error)
	MarkDesiredApplied(ctx context.Context, id string) error
	MarkDesiredError(ctx context.Context, id, msg string) error

	RecordEvent(ctx context.Context, ev model.Event) (model.Event, error)
	ListEvents(ctx context.Context, since int64, limit int) ([]model.Event, int64, error)

	UpsertBuild(ctx context.Context, b model.BuildSummary) error
	ListBuilds(ctx context.Context) ([]model.BuildSummary, error)
}

// Rec builds a minimal NodeRecord fixture for use in tests.
func Rec(id, onion, lifecycle string) model.NodeRecord {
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

// RunContractTests runs the full estate-store contract suite against the provided store.
// truncate is called before the suite to wipe any pre-existing state; pass nil for a
// freshly opened in-memory SQLite store where every open starts clean.
func RunContractTests(t *testing.T, s EstateStore, truncate func(context.Context) error) {
	t.Helper()
	ctx := context.Background()
	if truncate != nil {
		if err := truncate(ctx); err != nil {
			t.Fatalf("truncate: %v", err)
		}
	}

	t.Run("ConfigRoundTrip", func(t *testing.T) {
		if _, ok, err := s.ConfigFor(ctx, "n1"); err != nil || ok {
			t.Fatalf("expected no config before record (ok=%v err=%v)", ok, err)
		}

		cfg := model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000", "9000": "127.0.0.1:9000"}}
		if err := s.RecordConfig(ctx, "n1", cfg); err != nil {
			t.Fatal(err)
		}
		// Upsert: a second record replaces the first.
		if err := s.RecordConfig(ctx, "n1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:4000"}}); err != nil {
			t.Fatal(err)
		}

		got, ok, err := s.ConfigFor(ctx, "n1")
		if err != nil || !ok {
			t.Fatalf("ConfigFor: ok=%v err=%v", ok, err)
		}
		if len(got.Ports) != 1 || got.Ports["8080"] != "127.0.0.1:4000" {
			t.Fatalf("got %+v, want the upserted single mapping", got)
		}

		all, err := s.LatestConfigs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if all["n1"].Ports["8080"] != "127.0.0.1:4000" {
			t.Fatalf("LatestConfigs = %+v", all)
		}
	})

	t.Run("UpsertInsertsAndUpdates", func(t *testing.T) {
		if err := s.UpsertNodes(ctx, []model.NodeRecord{Rec("a", "aaaa.onion", "active")}); err != nil {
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
		if err := s.UpsertNodes(ctx, []model.NodeRecord{Rec("a", "zzzz.onion", "active")}); err != nil {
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
	})

	// The optional profile and arch fields must survive a mirror round-trip, so the
	// gateway (and the SPA) see the arch the node was built for.
	t.Run("UpsertRoundTripsProfileAndArch", func(t *testing.T) {
		r := Rec("arch-node", "arch.onion", "active")
		prof := gen.ProvisioningRecordProfileDebug
		arch := gen.ProvisioningRecordArchArmv6L
		r.Profile = &prof
		r.Arch = &arch
		if err := s.UpsertNodes(ctx, []model.NodeRecord{r}); err != nil {
			t.Fatal(err)
		}

		got, err := s.GetNode(ctx, "arch-node")
		if err != nil {
			t.Fatal(err)
		}
		if got.Profile == nil || *got.Profile != prof {
			t.Errorf("profile not round-tripped: %v", got.Profile)
		}
		if got.Arch == nil || *got.Arch != arch {
			t.Errorf("arch not round-tripped: %v", got.Arch)
		}
	})

	t.Run("UpsertEmptyIsNoop", func(t *testing.T) {
		if err := s.UpsertNodes(ctx, nil); err != nil {
			t.Fatalf("empty upsert should be a no-op, got %v", err)
		}
	})

	t.Run("GetNodeNotFound", func(t *testing.T) {
		_, err := s.GetNode(ctx, "nope")
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("SyncResultAdvancesCursorOnSuccess", func(t *testing.T) {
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
	})

	t.Run("HealthSamplesLatest", func(t *testing.T) {
		if _, ok, err := s.LatestSample(ctx, "ha"); ok || err != nil {
			t.Fatalf("no sample yet: ok=%v err=%v", ok, err)
		}

		s.RecordSample(ctx, model.HealthSample{NodeID: "ha", CheckedAt: "t1", Reachable: false, RTTMs: 10, Detail: "500"})
		s.RecordSample(ctx, model.HealthSample{NodeID: "ha", CheckedAt: "t2", Reachable: true, RTTMs: 20, Detail: "200 OK"})
		s.RecordSample(ctx, model.HealthSample{NodeID: "hb", CheckedAt: "t3", Reachable: true, RTTMs: 5, Detail: "200 OK"})

		got, ok, err := s.LatestSample(ctx, "ha")
		if err != nil || !ok {
			t.Fatalf("latest: ok=%v err=%v", ok, err)
		}
		if !got.Reachable || got.CheckedAt != "t2" || got.RTTMs != 20 {
			t.Fatalf("latest sample for ha wrong: %+v", got)
		}

		all, err := s.LatestSamples(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(all) < 2 || !all["ha"].Reachable || all["ha"].CheckedAt != "t2" || !all["hb"].Reachable {
			t.Fatalf("latest-per-node wrong: %+v", all)
		}
	})

	t.Run("SyncResultKeepsCursorOnError", func(t *testing.T) {
		s.SetSyncResult(ctx, 77, nil)

		s.SetSyncResult(ctx, 99, context.DeadlineExceeded) // cursor must NOT advance
		if c, _ := s.Cursor(ctx); c != 77 {
			t.Fatalf("cursor advanced on error: %d, want 77", c)
		}
		st, _ := s.SyncStatus(ctx)
		if st.LastError == "" {
			t.Fatal("expected last_error to be recorded")
		}
	})

	t.Run("RecordAndListEvents", func(t *testing.T) {
		a, err := s.RecordEvent(ctx, model.Event{Type: model.EvNodeOnline, NodeID: "ev1", Message: "node online"})
		if err != nil {
			t.Fatal(err)
		}
		if a.ID == 0 || a.Ts == "" || a.Severity != model.SevInfo {
			t.Fatalf("stored event under-populated: %+v", a)
		}
		b, _ := s.RecordEvent(ctx, model.Event{Type: model.EvNodeOffline, NodeID: "ev1", Severity: model.SevWarn, Message: "node offline"})

		evs, cursor, err := s.ListEvents(ctx, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) < 2 {
			t.Fatalf("expected at least 2 events, got %d", len(evs))
		}
		if cursor != b.ID {
			t.Fatalf("cursor = %d, want %d", cursor, b.ID)
		}

		// since= filters forward from a.
		after, cur2, _ := s.ListEvents(ctx, a.ID, 100)
		if len(after) < 1 || after[0].ID != b.ID || cur2 != b.ID {
			t.Fatalf("since filter wrong: %+v cur=%d", after, cur2)
		}
	})

	t.Run("BuildHistoryRoundTrip", func(t *testing.T) {
		const bj1Started = "2026-06-01T12:00:00Z"
		b1 := model.BuildSummary{JobID: "bj1", NodeID: "bn1", State: "queued", StartedAt: bj1Started}
		if err := s.UpsertBuild(ctx, b1); err != nil {
			t.Fatal(err)
		}
		b1.State = "running"
		if err := s.UpsertBuild(ctx, b1); err != nil {
			t.Fatal(err)
		}
		b1.State = "succeeded"
		b1.FinishedAt = "2026-06-01T12:01:00Z"
		if err := s.UpsertBuild(ctx, b1); err != nil {
			t.Fatal(err)
		}

		builds, err := s.ListBuilds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var bj1 *model.BuildSummary
		rows := 0
		for i := range builds {
			if builds[i].JobID == "bj1" {
				rows++
				bj1 = &builds[i]
			}
		}
		if rows != 1 {
			t.Fatalf("build bj1 rows = %d, want 1", rows)
		}
		if bj1.NodeID != "bn1" || bj1.State != "succeeded" {
			t.Fatalf("unexpected build: %+v", bj1)
		}
		if bj1.StartedAt != bj1Started {
			t.Fatalf("started_at = %q, want the Factory's %q", bj1.StartedAt, bj1Started)
		}
		if bj1.FinishedAt == "" {
			t.Fatalf("succeeded build should have finished_at: %+v", bj1)
		}
		if bj1.Error != "" {
			t.Fatalf("succeeded build should have no error: %+v", bj1)
		}

		// A failed build records the Factory's error.
		b2 := model.BuildSummary{
			JobID: "bj2", NodeID: "bn2", State: "failed",
			StartedAt: "2026-06-01T13:00:00Z", FinishedAt: "2026-06-01T13:01:00Z",
			Error: "compile error",
		}
		if err := s.UpsertBuild(ctx, b2); err != nil {
			t.Fatal(err)
		}
		builds, _ = s.ListBuilds(ctx)
		var bj2 *model.BuildSummary
		for i := range builds {
			if builds[i].JobID == "bj2" {
				bj2 = &builds[i]
			}
		}
		if bj2 == nil || bj2.State != "failed" || bj2.Error != "compile error" {
			t.Fatalf("failed build not recorded right: %+v", bj2)
		}
	})

	t.Run("DesiredRoundTrip", func(t *testing.T) {
		if _, ok, err := s.DesiredConfig(ctx, "dr1"); err != nil || ok {
			t.Fatalf("expected no desired before set (ok=%v err=%v)", ok, err)
		}

		if err := s.SetDesired(ctx, "dr1", model.NodeConfig{
			Ports:     map[string]string{"8080": "127.0.0.1:3000", "9000": "127.0.0.1:9000"},
			Inventory: []string{"/proc/meminfo", "/proc/loadavg"},
		}); err != nil {
			t.Fatal(err)
		}
		d, ok, err := s.DesiredConfig(ctx, "dr1")
		if err != nil || !ok {
			t.Fatalf("DesiredConfig: ok=%v err=%v", ok, err)
		}
		if len(d.Ports) != 2 || d.Ports["8080"] != "127.0.0.1:3000" {
			t.Fatalf("ports = %+v", d.Ports)
		}
		if len(d.Inventory) != 2 || d.Inventory[0] != "/proc/meminfo" {
			t.Fatalf("inventory = %+v", d.Inventory)
		}
		if d.UpdatedAt == "" {
			t.Fatal("updated_at should be stamped on set")
		}
		if d.AppliedAt != "" || d.LastError != "" {
			t.Fatalf("a fresh desired has no applied_at/last_error: %+v", d)
		}

		if err := s.SetDesired(ctx, "dr1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:4000"}}); err != nil {
			t.Fatal(err)
		}
		d, _, _ = s.DesiredConfig(ctx, "dr1")
		if len(d.Ports) != 1 || d.Ports["8080"] != "127.0.0.1:4000" {
			t.Fatalf("upsert did not replace the map: %+v", d.Ports)
		}
		if len(d.Inventory) != 0 {
			t.Fatalf("upsert should replace inventory too: %+v", d.Inventory)
		}
	})

	t.Run("DesiredAppliedAndError", func(t *testing.T) {
		if err := s.SetDesired(ctx, "dae1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000"}}); err != nil {
			t.Fatal(err)
		}

		if err := s.MarkDesiredError(ctx, "dae1", "bad target"); err != nil {
			t.Fatal(err)
		}
		d, _, _ := s.DesiredConfig(ctx, "dae1")
		if d.LastError != "bad target" || d.AttemptedAt == "" {
			t.Fatalf("error not recorded: %+v", d)
		}

		if err := s.SetDesired(ctx, "dae1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3001"}}); err != nil {
			t.Fatal(err)
		}
		if d, _, _ := s.DesiredConfig(ctx, "dae1"); d.LastError != "" {
			t.Fatalf("edit should clear last_error, got %q", d.LastError)
		}

		if err := s.MarkDesiredError(ctx, "dae1", "again"); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkDesiredApplied(ctx, "dae1"); err != nil {
			t.Fatal(err)
		}
		d, _, _ = s.DesiredConfig(ctx, "dae1")
		if d.AppliedAt == "" || d.LastError != "" {
			t.Fatalf("apply should set applied_at and clear error: %+v", d)
		}
	})

	t.Run("DeleteNodeUnknownReturnsNotFound", func(t *testing.T) {
		if err := s.DeleteNode(ctx, "no-such-node"); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("DeleteNode unknown = %v, want ErrNotFound", err)
		}
	})

	t.Run("DeleteNodeRemovesNodeThenNotFound", func(t *testing.T) {
		if err := s.UpsertNodes(ctx, []model.NodeRecord{Rec("del2", "del2.onion", "active")}); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteNode(ctx, "del2"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetNode(ctx, "del2"); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("GetNode after delete = %v, want ErrNotFound", err)
		}
		if err := s.DeleteNode(ctx, "del2"); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("second delete = %v, want ErrNotFound", err)
		}
	})

	t.Run("DeleteNodeDropsDesired", func(t *testing.T) {
		if err := s.UpsertNodes(ctx, []model.NodeRecord{Rec("del1", "del1.onion", "active")}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetDesired(ctx, "del1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.RecordConfig(ctx, "del1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000"}}); err != nil {
			t.Fatal(err)
		}

		if err := s.DeleteNode(ctx, "del1"); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := s.DesiredConfig(ctx, "del1"); ok {
			t.Fatal("desired config should be gone after delete")
		}
		if _, ok, _ := s.ConfigFor(ctx, "del1"); ok {
			t.Fatal("observed config should be gone after delete")
		}
	})

	t.Run("SysInfoKeepsAbsentValues", func(t *testing.T) {
		uptime, swap := int64(42), uint64(0)
		if err := s.RecordSysInfo(ctx, "sys1", model.SysInfo{User: "node", HostStats: model.HostStats{
			UptimeS: &uptime, SwapTotalBytes: &swap,
			Temperatures: []model.Temperature{{Label: "cpu", Celsius: 47.5}},
		}}); err != nil {
			t.Fatal(err)
		}
		si, ok, err := s.SysInfoFor(ctx, "sys1")
		if err != nil || !ok {
			t.Fatalf("SysInfoFor: ok=%v err=%v", ok, err)
		}
		if si.UptimeS == nil || *si.UptimeS != 42 || si.SwapTotalBytes == nil || *si.SwapTotalBytes != 0 {
			t.Fatalf("set values lost: %+v", si)
		}
		if si.Load1 != nil || si.User != "node" {
			t.Fatalf("load1 = %v, user = %q", si.Load1, si.User)
		}
		if len(si.Temperatures) != 1 || si.Temperatures[0] != (model.Temperature{Label: "cpu", Celsius: 47.5}) {
			t.Fatalf("temperatures = %+v", si.Temperatures)
		}
	})

	t.Run("ObservedConfigRoundTripsInventory", func(t *testing.T) {
		if err := s.RecordConfig(ctx, "inv1", model.NodeConfig{
			Ports:     map[string]string{"8080": "127.0.0.1:3000"},
			Inventory: []string{"/proc/cpuinfo"},
		}); err != nil {
			t.Fatal(err)
		}
		cfg, ok, err := s.ConfigFor(ctx, "inv1")
		if err != nil || !ok {
			t.Fatalf("ConfigFor: ok=%v err=%v", ok, err)
		}
		if len(cfg.Inventory) != 1 || cfg.Inventory[0] != "/proc/cpuinfo" {
			t.Fatalf("observed inventory = %+v", cfg.Inventory)
		}
	})
}
