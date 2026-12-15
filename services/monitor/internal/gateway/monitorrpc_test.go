package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/gen/monitor/v1/monitorv1connect"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

func newMonitorClient(t *testing.T, s store.Store, factoryConfigured bool) monitorv1connect.MonitorServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	path, h := monitorv1connect.NewMonitorServiceHandler(NewMonitorServer(s, factoryConfigured))
	mux.Handle(path, h)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return monitorv1connect.NewMonitorServiceClient(http.DefaultClient, ts.URL)
}

func TestMonitorListNodesReachable(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.UpsertNodes(ctx, []model.NodeRecord{rec("n1", "aaaa.onion", "active")}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSample(ctx, model.HealthSample{NodeID: "n1", CheckedAt: "2026-06-02T00:00:00Z", Reachable: true, RTTMs: 42}); err != nil {
		t.Fatal(err)
	}
	resp, err := newMonitorClient(t, s, true).ListNodes(ctx, connect.NewRequest(&monitorv1.ListNodesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	nodes := resp.Msg.GetNodes()
	if len(nodes) != 1 || nodes[0].GetRecord().GetId() != "n1" {
		t.Fatalf("nodes = %+v", nodes)
	}
	if nodes[0].GetReachability() != monitorv1.Reachability_REACHABILITY_REACHABLE || nodes[0].GetRttMs() != 42 {
		t.Fatalf("health = %v rtt=%d", nodes[0].GetReachability(), nodes[0].GetRttMs())
	}
}

func TestMonitorListNodesUnknownWhenUnprobed(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.UpsertNodes(ctx, []model.NodeRecord{rec("n2", "bbbb.onion", "active")}); err != nil {
		t.Fatal(err)
	}
	resp, err := newMonitorClient(t, s, true).ListNodes(ctx, connect.NewRequest(&monitorv1.ListNodesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Msg.GetNodes()[0].GetReachability() != monitorv1.Reachability_REACHABILITY_UNKNOWN {
		t.Fatal("want UNKNOWN for an unprobed node")
	}
}

func TestMonitorListNodesUnreachable(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.UpsertNodes(ctx, []model.NodeRecord{rec("n3", "cccc.onion", "active")}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSample(ctx, model.HealthSample{NodeID: "n3", CheckedAt: "2026-06-02T00:00:00Z", Reachable: false}); err != nil {
		t.Fatal(err)
	}
	resp, err := newMonitorClient(t, s, true).ListNodes(ctx, connect.NewRequest(&monitorv1.ListNodesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Msg.GetNodes()[0].GetReachability() != monitorv1.Reachability_REACHABILITY_UNREACHABLE {
		t.Fatalf("want UNREACHABLE for a probed-but-down node, got %v", resp.Msg.GetNodes()[0].GetReachability())
	}
}

func TestMonitorGetNodeNotFound(t *testing.T) {
	_, err := newMonitorClient(t, openTestStore(t), true).GetNode(context.Background(),
		connect.NewRequest(&monitorv1.GetNodeRequest{Id: "ghost"}))
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeNotFound {
		t.Fatalf("want CodeNotFound, got %v", err)
	}
}

func TestMonitorGetSyncStatus(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.SetSyncResult(ctx, 7, nil); err != nil {
		t.Fatal(err)
	}
	resp, err := newMonitorClient(t, s, true).GetSyncStatus(ctx, connect.NewRequest(&monitorv1.GetSyncStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Msg.GetFactoryConfigured() || resp.Msg.GetCursor() != 7 {
		t.Fatalf("status = %+v", resp.Msg)
	}
	if resp.Msg.GetLastSyncedAt() == "" {
		t.Error("last_synced_at not populated (LastSyncAt -> LastSyncedAt mapping)")
	}
}

func TestMonitorListNodesCarriesConfigState(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.UpsertNodes(ctx, []model.NodeRecord{rec("n1", "aaaa.onion", "active")}); err != nil {
		t.Fatal(err)
	}
	// Last-observed config differs from the desired intent -> pending.
	if err := s.RecordConfig(ctx, "n1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDesired(ctx, "n1", model.NodeConfig{Ports: map[string]string{"8443": "127.0.0.1:443"}}); err != nil {
		t.Fatal(err)
	}
	uptime := int64(1234)
	if err := s.RecordSysInfo(ctx, "n1", model.SysInfo{HostStats: model.HostStats{
		UptimeS: &uptime, Temperatures: []model.Temperature{{Label: "cpu", Celsius: 47.5}}}}); err != nil {
		t.Fatal(err)
	}
	resp, err := newMonitorClient(t, s, true).ListNodes(ctx, connect.NewRequest(&monitorv1.ListNodesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	n := resp.Msg.GetNodes()[0]
	if n.GetConfig().GetPorts()["8080"] != "127.0.0.1:3000" {
		t.Fatalf("config = %+v", n.GetConfig())
	}
	if n.GetDesired().GetPorts()["8443"] != "127.0.0.1:443" {
		t.Fatalf("desired = %+v", n.GetDesired())
	}
	if !n.GetPending() {
		t.Fatal("want pending=true when observed config differs from desired")
	}
	if n.GetSysinfo().GetUptimeS() != 1234 {
		t.Fatalf("sysinfo = %+v", n.GetSysinfo())
	}
	if n.GetSysinfo().Load1 != nil {
		t.Fatal("an absent load1 must stay unset")
	}
	if ts := n.GetSysinfo().GetTemperatures(); len(ts) != 1 || ts[0].GetLabel() != "cpu" || ts[0].GetCelsius() != 47.5 {
		t.Fatalf("temperatures = %+v", ts)
	}
}

func TestMonitorListEventsAndBuilds(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	hub.NewRecorder(s, nil, func(string, ...any) {}).Record(ctx,
		model.Event{Type: "node_revoked", NodeID: "n1", Severity: "warn", Message: "revoked"})
	if err := s.UpsertBuild(ctx, model.BuildSummary{
		JobID: "j1", NodeID: "n1", State: "succeeded",
		StartedAt: "2026-06-01T12:00:00Z", FinishedAt: "2026-06-01T12:01:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	c := newMonitorClient(t, s, true)
	ev, err := c.ListEvents(ctx, connect.NewRequest(&monitorv1.ListEventsRequest{}))
	if err != nil || len(ev.Msg.GetEvents()) != 1 {
		t.Fatalf("events err=%v n=%d", err, len(ev.Msg.GetEvents()))
	}
	bl, err := c.ListBuilds(ctx, connect.NewRequest(&monitorv1.ListBuildsRequest{}))
	if err != nil || len(bl.Msg.GetBuilds()) != 1 {
		t.Fatalf("builds err=%v n=%d", err, len(bl.Msg.GetBuilds()))
	}
}

func TestGetNodePendingTracksDivergence(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.UpsertNodes(ctx, []model.NodeRecord{rec("n1", "aaaa.onion", "active")}); err != nil {
		t.Fatal(err)
	}
	want := model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000"}, Inventory: []string{"a", "b"}}
	if err := s.SetDesired(ctx, "n1", want); err != nil {
		t.Fatal(err)
	}
	c := newMonitorClient(t, s, true)
	pending := func() bool {
		t.Helper()
		resp, err := c.GetNode(ctx, connect.NewRequest(&monitorv1.GetNodeRequest{Id: "n1"}))
		if err != nil {
			t.Fatal(err)
		}
		return resp.Msg.GetNode().GetPending()
	}
	if !pending() {
		t.Fatal("never observed: want pending")
	}
	diverged := model.NodeConfig{Ports: want.Ports, Inventory: []string{"b", "a"}}
	if err := s.RecordConfig(ctx, "n1", diverged); err != nil {
		t.Fatal(err)
	}
	if !pending() {
		t.Fatal("reordered inventory: want pending")
	}
	if err := s.RecordConfig(ctx, "n1", want); err != nil {
		t.Fatal(err)
	}
	if pending() {
		t.Fatal("converged: want not pending")
	}
}
