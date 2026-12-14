package console

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

func rosterSnapshot(nodes ...*monitorv1.Node) *monitorv1.WatchRosterResponse {
	return &monitorv1.WatchRosterResponse{Kind: &monitorv1.WatchRosterResponse_Snapshot{
		Snapshot: &monitorv1.RosterSnapshot{Nodes: nodes},
	}}
}

func rosterChange(kind monitorv1.ChangeKind, id string, n *monitorv1.Node) *monitorv1.WatchRosterResponse {
	return &monitorv1.WatchRosterResponse{Kind: &monitorv1.WatchRosterResponse_Change{
		Change: &monitorv1.RosterChange{Kind: kind, Id: id, Node: n},
	}}
}

func revokedNode(id string) *monitorv1.Node {
	return &monitorv1.Node{
		Record:       &factoryv1.ProvisioningRecord{Id: id, Lifecycle: factoryv1.Lifecycle_LIFECYCLE_REVOKED},
		Reachability: monitorv1.Reachability_REACHABILITY_UNKNOWN,
	}
}

// TestRosterFlipsLifecycleLive is the end-to-end proof of the stale-lifecycle fix: over
// the live WatchRoster stream a node's lifecycle flips active->revoked without a
// reconnect, and the reachability the telemetry stream set survives the roster update.
func TestRosterFlipsLifecycleLive(t *testing.T) {
	gate := make(chan struct{})
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{node("n1", monitorv1.Reachability_REACHABILITY_REACHABLE)}}, nil
		},
		WatchTelemetryFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
			_ = s.Send(&monitorv1.WatchTelemetryResponse{Kind: &monitorv1.WatchTelemetryResponse_Sample{
				Sample: &monitorv1.TelemetrySample{Id: "n1", Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE, RttMs: 42, CheckedAt: "t1"},
			}})
			<-ctx.Done()
			return ctx.Err()
		},
		WatchRosterFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchRosterResponse]) error {
			// Seed n1 active, then (once the test confirms telemetry landed) flip it to
			// revoked. The revoked frame carries reachability UNKNOWN: if the merge
			// clobbered reachability the assertion below would catch it.
			_ = s.Send(rosterSnapshot(node("n1", monitorv1.Reachability_REACHABILITY_REACHABLE)))
			<-gate
			_ = s.Send(rosterChange(monitorv1.ChangeKind_CHANGE_KIND_UPDATED, "n1", revokedNode("n1")))
			<-ctx.Done()
			return ctx.Err()
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)

	// Telemetry establishes reachable/42 while the lifecycle is still active.
	waitFor(t, func() bool {
		s := core.Snapshot()
		return len(s.Nodes) == 1 && s.Nodes[0].Lifecycle == "active" &&
			s.Nodes[0].Reachability == "reachable" && s.Nodes[0].RTTMs == 42
	})
	close(gate) // release the roster UPDATE -> revoked

	// Lifecycle flips live AND the telemetry-owned reachability is preserved.
	waitFor(t, func() bool {
		s := core.Snapshot()
		return len(s.Nodes) == 1 && s.Nodes[0].Lifecycle == "revoked" &&
			s.Nodes[0].Reachability == "reachable" && s.Nodes[0].RTTMs == 42
	})
}

// TestApplyRosterChangePreservesReachability unit-tests the field-ownership merge: a
// roster UPDATE sets lifecycle but leaves the telemetry-owned reachability/rtt intact.
func TestApplyRosterChangePreservesReachability(t *testing.T) {
	c := New(nil)
	c.applyRosterSnapshot([]*monitorv1.Node{node("n1", monitorv1.Reachability_REACHABILITY_REACHABLE)})
	c.applyTelemetry(&monitorv1.WatchTelemetryResponse{Kind: &monitorv1.WatchTelemetryResponse_Sample{
		Sample: &monitorv1.TelemetrySample{Id: "n1", Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE, RttMs: 42, CheckedAt: "t1"},
	}})
	c.applyRosterChange(rosterChange(monitorv1.ChangeKind_CHANGE_KIND_UPDATED, "n1", revokedNode("n1")).GetChange())

	s := c.Snapshot()
	if len(s.Nodes) != 1 {
		t.Fatalf("want 1 node, got %d", len(s.Nodes))
	}
	n := s.Nodes[0]
	if n.Lifecycle != "revoked" {
		t.Errorf("lifecycle = %q, want revoked", n.Lifecycle)
	}
	if n.Reachability != "reachable" || n.RTTMs != 42 {
		t.Errorf("reachability/rtt = %q/%d, want reachable/42 (telemetry must survive a roster update)", n.Reachability, n.RTTMs)
	}
}

// TestApplyRosterChangeAddRemove unit-tests live membership: ADDED inserts, REMOVED drops.
func TestApplyRosterChangeAddRemove(t *testing.T) {
	c := New(nil)
	c.applyRosterChange(rosterChange(monitorv1.ChangeKind_CHANGE_KIND_ADDED, "n2", node("n2", monitorv1.Reachability_REACHABILITY_REACHABLE)).GetChange())
	if got := len(c.Snapshot().Nodes); got != 1 {
		t.Fatalf("after ADDED: want 1 node, got %d", got)
	}
	c.applyRosterChange(rosterChange(monitorv1.ChangeKind_CHANGE_KIND_REMOVED, "n2", nil).GetChange())
	if got := len(c.Snapshot().Nodes); got != 0 {
		t.Fatalf("after REMOVED: want 0 nodes, got %d", got)
	}
}

// TestApplyRosterSnapshotReconciles unit-tests that a fresh snapshot adds the new,
// drops the absent, and preserves the telemetry-owned reachability on survivors.
func TestApplyRosterSnapshotReconciles(t *testing.T) {
	c := New(nil)
	c.applyRosterSnapshot([]*monitorv1.Node{
		node("a", monitorv1.Reachability_REACHABILITY_REACHABLE),
		node("b", monitorv1.Reachability_REACHABILITY_REACHABLE),
	})
	c.applyTelemetry(&monitorv1.WatchTelemetryResponse{Kind: &monitorv1.WatchTelemetryResponse_Sample{
		Sample: &monitorv1.TelemetrySample{Id: "b", Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE, RttMs: 7},
	}})
	// New snapshot drops "a", keeps "b" (carrying reachability UNKNOWN).
	c.applyRosterSnapshot([]*monitorv1.Node{node("b", monitorv1.Reachability_REACHABILITY_UNKNOWN)})

	s := c.Snapshot()
	if len(s.Nodes) != 1 || s.Nodes[0].ID != "b" {
		t.Fatalf("want only node b, got %+v", s.Nodes)
	}
	if s.Nodes[0].Reachability != "reachable" || s.Nodes[0].RTTMs != 7 {
		t.Errorf("reachability/rtt = %q/%d, want reachable/7 (snapshot must not clobber telemetry)", s.Nodes[0].Reachability, s.Nodes[0].RTTMs)
	}
}
