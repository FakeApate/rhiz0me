package console

import (
	"context"
	"testing"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"

	"google.golang.org/protobuf/proto"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

// A refresh stores the live sysinfo from the same GetSysInfo response in the node view.
func TestRefreshHostSourcesStoresLiveSysInfo(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{{
				Record:  &factoryv1.ProvisioningRecord{Id: "n1"},
				Sysinfo: &monitorv1.SysInfo{UptimeS: proto.Int64(1), User: "old"},
			}}}, nil
		},
		SysInfoFn: func(*monitorv1.GetSysInfoRequest) (*monitorv1.GetSysInfoResponse, error) {
			return &monitorv1.GetSysInfoResponse{
				Sysinfo: &monitorv1.SysInfo{UptimeS: proto.Int64(99), Load1: proto.Float64(1.5), User: "live"},
				Host:    map[string]string{"/etc/a": "x"},
			}, nil
		},
	})
	c := New(client.NewMonitor(addr, mtlstest.ID))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	waitFor(t, func() bool { s := c.Snapshot(); return len(s.Nodes) == 1 })

	if err := c.RefreshHostSources(ctx, "n1"); err != nil {
		t.Fatalf("RefreshHostSources: %v", err)
	}
	si := c.Snapshot().Nodes[0].SysInfo
	if si.UptimeS != 99 || si.Load1 != 1.5 || si.User != "live" {
		t.Fatalf("sysinfo = %+v, want the live values", si)
	}
}
