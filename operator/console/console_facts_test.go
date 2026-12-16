package console

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

// A refresh stores the live values in the node view.
func TestRefreshSysInfoStoresLiveValues(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{{
				Record:  &factoryv1.ProvisioningRecord{Id: "n1"},
				Sysinfo: &monitorv1.SysInfo{UptimeS: proto.Int64(1), User: "old"},
			}}}, nil
		},
		SysInfoFn: func(*monitorv1.GetSysInfoRequest) (*monitorv1.GetSysInfoResponse, error) {
			return &monitorv1.GetSysInfoResponse{
				Sysinfo: &monitorv1.SysInfo{UptimeS: proto.Int64(99), Load1: proto.Float64(1.5), User: "live", OnionStatus: "running"},
			}, nil
		},
	})
	c := New(client.NewMonitor(addr, mtlstest.ID))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	waitFor(t, func() bool { s := c.Snapshot(); return len(s.Nodes) == 1 })

	if err := c.RefreshSysInfo(ctx, "n1"); err != nil {
		t.Fatalf("RefreshSysInfo: %v", err)
	}
	si := c.Snapshot().Nodes[0].SysInfo
	if si.OnionStatus != "running" {
		t.Fatalf("onion status = %q, want the live value", si.OnionStatus)
	}
	if !slices.Contains(si.Facts, Fact{"uptime", "1m"}) || !slices.Contains(si.Facts, Fact{"user", "live"}) {
		t.Fatalf("sysinfo = %+v, want the live values", si)
	}
}

func TestRefreshInventoryKeepsOlderFactsOnError(t *testing.T) {
	var calls atomic.Int32
	addr := monitortest.Start(t, &monitortest.Fake{
		InventoryFn: func(*monitorv1.GetInventoryRequest) (*monitorv1.GetInventoryResponse, error) {
			if calls.Add(1) == 1 {
				return &monitorv1.GetInventoryResponse{Inventory: &monitorv1.HostInventory{
					Mainboard: &monitorv1.HostBoard{Name: "X570"}}}, nil
			}
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("node unreachable"))
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID))
	ctx := context.Background()
	if _, ok := core.InventoryFor("n1"); ok {
		t.Fatal("cache present before any fetch")
	}
	if err := core.RefreshInventory(ctx, "n1"); err != nil {
		t.Fatal(err)
	}
	first, _ := core.InventoryFor("n1")
	if err := core.RefreshInventory(ctx, "n1"); err == nil {
		t.Fatal("want error")
	}
	v, ok := core.InventoryFor("n1")
	if !ok || !slices.Contains(v.Facts, Fact{"mainboard", "X570"}) || !v.FetchedAt.Equal(first.FetchedAt) || v.Err == "" {
		t.Fatalf("view = %+v", v)
	}
}
