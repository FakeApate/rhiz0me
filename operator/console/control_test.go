package console

import (
	"context"
	"testing"
	"time"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

func TestCorePushConfigUpdatesModel(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		PushFn: func(r *monitorv1.PushConfigRequest) (*monitorv1.PushConfigResponse, error) {
			return &monitorv1.PushConfigResponse{Config: r.GetConfig(), Pending: true}, nil
		},
		GetFn: func(*monitorv1.GetNodeRequest) (*monitorv1.GetNodeResponse, error) {
			return &monitorv1.GetNodeResponse{Node: &monitorv1.Node{
				Record:  &factoryv1.ProvisioningRecord{Id: "n1", Lifecycle: factoryv1.Lifecycle_LIFECYCLE_ACTIVE},
				Desired: &monitorv1.NodeConfig{Ports: map[string]string{"8443": "127.0.0.1:443"}},
				Pending: true,
			}}, nil
		},
	})
	core := New(client.NewMonitor(addr, mtlstest.ID))
	core.nodes["n1"] = NodeView{ID: "n1"} // PushConfig refreshes only roster nodes
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	applied, pending, err := core.PushConfig(ctx, "n1", ConfigView{Ports: map[string]string{"8443": "127.0.0.1:443"}})
	if err != nil || !pending || applied.Ports["8443"] != "127.0.0.1:443" {
		t.Fatalf("applied=%+v pending=%v err=%v", applied, pending, err)
	}
	// The model now reflects the refreshed node (desired + pending).
	var nv NodeView
	for _, n := range core.Snapshot().Nodes {
		if n.ID == "n1" {
			nv = n
		}
	}
	if !nv.Pending || nv.Desired.Ports["8443"] != "127.0.0.1:443" {
		t.Fatalf("model not refreshed: %+v", nv)
	}
}
