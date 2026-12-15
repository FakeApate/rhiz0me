package cli

import (
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
)

func TestMonitorLs(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{{
				Record:       &factoryv1.ProvisioningRecord{Id: "n1", Lifecycle: factoryv1.Lifecycle_LIFECYCLE_ACTIVE},
				Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE,
				RttMs:        42,
			}}}, nil
		},
	})
	out := run(t, "monitor", "ls", "--monitor-addr", addr)
	if !strings.Contains(out, "n1") || !strings.Contains(out, "reachable") {
		t.Fatalf("missing estate row: %q", out)
	}
}

func TestMonitorInspect(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		GetFn: func(*monitorv1.GetNodeRequest) (*monitorv1.GetNodeResponse, error) {
			return &monitorv1.GetNodeResponse{Node: &monitorv1.Node{
				Record:       &factoryv1.ProvisioningRecord{Id: "n1", OnionUrl: "abc.onion", Lifecycle: factoryv1.Lifecycle_LIFECYCLE_ACTIVE},
				Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE,
				RttMs:        7,
			}}, nil
		},
	})
	out := run(t, "monitor", "inspect", "n1", "--monitor-addr", addr)
	for _, want := range []string{"n1", "reachable", "abc.onion"} {
		if !strings.Contains(out, want) {
			t.Fatalf("inspect output missing %q: %q", want, out)
		}
	}
}

func TestMonitorLsJSON(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{{
				Record:       &factoryv1.ProvisioningRecord{Id: "n1"},
				Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE,
			}}}, nil
		},
	})
	out := run(t, "monitor", "ls", "--json", "--monitor-addr", addr)
	if !strings.Contains(out, `"reachability"`) || !strings.Contains(out, "n1") {
		t.Fatalf("json output missing expected fields: %q", out)
	}
}

func TestMonitorStatus(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		SyncFn: func(*monitorv1.GetSyncStatusRequest) (*monitorv1.GetSyncStatusResponse, error) {
			return &monitorv1.GetSyncStatusResponse{FactoryConfigured: true, Cursor: 5}, nil
		},
	})
	out := run(t, "monitor", "status", "--monitor-addr", addr)
	if !strings.Contains(out, "5") {
		t.Fatalf("status output: %q", out)
	}
}

func TestEventsList(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		EventsFn: func(*monitorv1.ListEventsRequest) (*monitorv1.ListEventsResponse, error) {
			return &monitorv1.ListEventsResponse{Events: []*monitorv1.Event{
				{Id: 1, Ts: "2026-06-02T00:00:00Z", Type: "node_revoked", Severity: "warn", Message: "revoked"},
			}, Cursor: 1}, nil
		},
	})
	out := run(t, "monitor", "events", "--monitor-addr", addr)
	if !strings.Contains(out, "node_revoked") {
		t.Fatalf("events output: %q", out)
	}
}

func TestBuildsList(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		BuildsFn: func(*monitorv1.ListBuildsRequest) (*monitorv1.ListBuildsResponse, error) {
			return &monitorv1.ListBuildsResponse{Builds: []*monitorv1.Build{
				{JobId: "j1", NodeId: "n1", State: "succeeded"},
			}}, nil
		},
	})
	out := run(t, "monitor", "builds", "--monitor-addr", addr)
	if !strings.Contains(out, "j1") || !strings.Contains(out, "succeeded") {
		t.Fatalf("builds output: %q", out)
	}
}

func TestMonitorInspectNotFound(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		GetFn: func(*monitorv1.GetNodeRequest) (*monitorv1.GetNodeResponse, error) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("nope"))
		},
	})
	out, err := runErr(t, "monitor", "inspect", "ghost", "--monitor-addr", addr)
	if err == nil || !strings.Contains(out+err.Error(), "ghost") {
		t.Fatalf("want not-found naming the id, got out=%q err=%v", out, err)
	}
}

func TestMonitorUnreachable(t *testing.T) {
	_, err := runErr(t, "monitor", "ls", "--monitor-addr", "https://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "monitor unreachable") {
		t.Fatalf("want monitor-unreachable message, got %v", err)
	}
}
