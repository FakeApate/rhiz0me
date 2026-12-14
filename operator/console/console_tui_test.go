package console

import (
	"context"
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

func TestNodeViewCarriesMgmtPortAndManifest(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{{
				Record: &factoryv1.ProvisioningRecord{Id: "n1", MgmtPort: 8081, ManifestSha256: "abc"},
			}}}, nil
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)

	waitFor(t, func() bool {
		s := core.Snapshot()
		return len(s.Nodes) == 1 && s.Nodes[0].MgmtPort == 8081 && s.Nodes[0].ManifestSHA256 == "abc"
	})
}

func TestMgmtPortOrDefault(t *testing.T) {
	if MgmtPortOrDefault(0) != 80 || MgmtPortOrDefault(8081) != 8081 {
		t.Fatal("MgmtPortOrDefault mismatch")
	}
}

func TestCoreSeedsEventHistory(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		EventsFn: func(r *monitorv1.ListEventsRequest) (*monitorv1.ListEventsResponse, error) {
			var out []*monitorv1.Event
			for id := int64(1); id <= 5; id++ {
				if id > r.GetSince() && len(out) < int(r.GetLimit()) {
					out = append(out, &monitorv1.Event{Id: id, Data: "d"})
				}
			}
			return &monitorv1.ListEventsResponse{Events: out}, nil
		},
		WatchEventsFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.Event]) error {
			_ = s.Send(&monitorv1.Event{Id: 5, Data: "d"})
			_ = s.Send(&monitorv1.Event{Id: 6, Data: "d"})
			<-ctx.Done()
			return ctx.Err()
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID), WithEventCap(4))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)

	waitFor(t, func() bool {
		ev := core.Snapshot().Events
		if len(ev) != 4 || ev[3].ID != 6 {
			return false
		}
		for i, want := range []int64{3, 4, 5, 6} {
			if ev[i].ID != want || ev[i].Data != "d" {
				return false
			}
		}
		return true
	})
}

func TestCorePollsSyncStatus(t *testing.T) {
	var calls atomic.Int32
	addr := monitortest.Start(t, &monitortest.Fake{
		SyncFn: func(*monitorv1.GetSyncStatusRequest) (*monitorv1.GetSyncStatusResponse, error) {
			at := "t2"
			if calls.Add(1) == 1 {
				at = "t1"
			}
			return &monitorv1.GetSyncStatusResponse{FactoryConfigured: true, LastSyncedAt: at}, nil
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID), WithSyncInterval(20*time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)

	waitFor(t, func() bool { return core.Snapshot().LastSyncedAt == "t2" })
}

func TestFocusRefreshesNode(t *testing.T) {
	var calls atomic.Int32
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: listN1,
		GetFn: func(*monitorv1.GetNodeRequest) (*monitorv1.GetNodeResponse, error) {
			n := &monitorv1.Node{Record: &factoryv1.ProvisioningRecord{Id: "n1"}}
			if calls.Add(1) == 1 {
				n.Pending = true
			} else {
				n.Config = &monitorv1.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000"}}
			}
			return &monitorv1.GetNodeResponse{Node: n}, nil
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID), WithFocusInterval(20*time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)

	core.Focus("n1")
	waitFor(t, func() bool {
		s := core.Snapshot()
		return len(s.Nodes) == 1 && s.Nodes[0].Config.Ports["8080"] == "127.0.0.1:3000"
	})
	core.Focus("")
	time.Sleep(40 * time.Millisecond) // let an in-flight tick finish
	before := calls.Load()
	time.Sleep(100 * time.Millisecond)
	if calls.Load() != before {
		t.Fatal("GetNode still called after Focus(\"\")")
	}
}

func TestRefreshHostSourcesKeepsOldOnError(t *testing.T) {
	var calls atomic.Int32
	addr := monitortest.Start(t, &monitortest.Fake{
		SysInfoFn: func(*monitorv1.GetSysInfoRequest) (*monitorv1.GetSysInfoResponse, error) {
			if calls.Add(1) == 1 {
				return &monitorv1.GetSysInfoResponse{Host: map[string]string{"/etc/os-release": "x"}}, nil
			}
			return nil, connect.NewError(connect.CodeUnavailable, nil)
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID))
	ctx := context.Background()
	if _, ok := core.HostSourcesFor("n1"); ok {
		t.Fatal("cache present before any fetch")
	}
	if err := core.RefreshHostSources(ctx, "n1"); err != nil {
		t.Fatal(err)
	}
	first, _ := core.HostSourcesFor("n1")
	if err := core.RefreshHostSources(ctx, "n1"); err == nil {
		t.Fatal("want error")
	}
	v, ok := core.HostSourcesFor("n1")
	if !ok || v.Files["/etc/os-release"] != "x" || !v.FetchedAt.Equal(first.FetchedAt) || v.Err == "" {
		t.Fatalf("view = %+v", v)
	}
}

func TestEventsSeedAgainAfterFirstWatchFrame(t *testing.T) {
	var calls atomic.Int32
	addr := monitortest.Start(t, &monitortest.Fake{
		EventsFn: func(r *monitorv1.ListEventsRequest) (*monitorv1.ListEventsResponse, error) {
			out := []*monitorv1.Event{}
			if calls.Add(1) > 1 && r.GetSince() < 1 {
				out = append(out, &monitorv1.Event{Id: 1})
			}
			return &monitorv1.ListEventsResponse{Events: out}, nil
		},
		WatchEventsFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.Event]) error {
			_ = s.Send(&monitorv1.Event{Id: 2})
			<-ctx.Done()
			return ctx.Err()
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)

	waitFor(t, func() bool { return len(core.Snapshot().Events) == 2 })
}

func listN1(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
	return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{{Record: &factoryv1.ProvisioningRecord{Id: "n1"}}}}, nil
}

func TestFocusDoesNotResurrectRemovedNode(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: listN1,
		GetFn: func(*monitorv1.GetNodeRequest) (*monitorv1.GetNodeResponse, error) {
			return &monitorv1.GetNodeResponse{Node: &monitorv1.Node{Record: &factoryv1.ProvisioningRecord{Id: "n1"}}}, nil
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID), WithFocusInterval(20*time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)

	waitFor(t, func() bool { return len(core.Snapshot().Nodes) == 1 })
	core.Focus("n1")
	core.applyRosterChange(&monitorv1.RosterChange{Kind: monitorv1.ChangeKind_CHANGE_KIND_REMOVED, Id: "n1"})
	time.Sleep(100 * time.Millisecond) // several focus intervals
	if n := len(core.Snapshot().Nodes); n != 0 {
		t.Fatalf("removed node came back: %d nodes", n)
	}
}
