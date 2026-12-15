package console

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

func node(id string, r monitorv1.Reachability) *monitorv1.Node {
	return &monitorv1.Node{
		Record:       &factoryv1.ProvisioningRecord{Id: id, Lifecycle: factoryv1.Lifecycle_LIFECYCLE_ACTIVE},
		Reachability: r,
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before deadline")
}

func TestCoreSeedsAndAppliesSamples(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{node("n1", monitorv1.Reachability_REACHABILITY_UNKNOWN)}}, nil
		},
		WatchTelemetryFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
			_ = s.Send(&monitorv1.WatchTelemetryResponse{Kind: &monitorv1.WatchTelemetryResponse_Sample{
				Sample: &monitorv1.TelemetrySample{Id: "n1", Reachability: monitorv1.Reachability_REACHABILITY_UNREACHABLE, RttMs: 99, CheckedAt: "t1"},
			}})
			<-ctx.Done()
			return ctx.Err()
		},
		WatchEventsFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.Event]) error {
			_ = s.Send(&monitorv1.Event{Id: 1, Type: "node_revoked"})
			<-ctx.Done()
			return ctx.Err()
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)

	waitFor(t, func() bool {
		s := core.Snapshot()
		return len(s.Nodes) == 1 && s.Nodes[0].Reachability == "unreachable" && s.Nodes[0].RTTMs == 99 &&
			len(s.Events) == 1 && s.Connected
	})
}

func TestCoreReconnectsAndReseeds(t *testing.T) {
	var calls atomic.Int32
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{node("n1", monitorv1.Reachability_REACHABILITY_REACHABLE)}}, nil
		},
		WatchTelemetryFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
			if calls.Add(1) == 1 {
				return errors.New("boom") // first connection drops immediately
			}
			_ = s.Send(&monitorv1.WatchTelemetryResponse{Kind: &monitorv1.WatchTelemetryResponse_Sample{
				Sample: &monitorv1.TelemetrySample{Id: "n1", Reachability: monitorv1.Reachability_REACHABILITY_UNREACHABLE},
			}})
			<-ctx.Done()
			return ctx.Err()
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID), WithRetryBackoff(time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)

	waitFor(t, func() bool {
		s := core.Snapshot()
		return len(s.Nodes) == 1 && s.Nodes[0].Reachability == "unreachable"
	})
	if calls.Load() < 2 {
		t.Fatalf("expected a reconnect, calls=%d", calls.Load())
	}
}
