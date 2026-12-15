package client

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

func TestMonitorListNodes(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{
				{SyncedAt: "2026-06-02T00:00:00Z", Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE},
			}}, nil
		},
	})
	nodes, err := NewMonitor(addr, mtlstest.ID).ListNodes(context.Background())
	if err != nil || len(nodes) != 1 {
		t.Fatalf("err=%v n=%d", err, len(nodes))
	}
}

func TestMonitorGetNodeNotFound(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		GetFn: func(*monitorv1.GetNodeRequest) (*monitorv1.GetNodeResponse, error) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("nope"))
		},
	})
	_, err := NewMonitor(addr, mtlstest.ID).GetNode(context.Background(), "x")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestMonitorUnreachable(t *testing.T) {
	_, err := NewMonitor("https://127.0.0.1:1", mtlstest.ID).ListNodes(context.Background())
	if !errors.Is(err, ErrMonitorUnreachable) {
		t.Fatalf("err = %v, want ErrMonitorUnreachable", err)
	}
}
