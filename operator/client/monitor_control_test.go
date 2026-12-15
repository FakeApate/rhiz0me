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

func TestClientPushConfigPending(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		PushFn: func(r *monitorv1.PushConfigRequest) (*monitorv1.PushConfigResponse, error) {
			return &monitorv1.PushConfigResponse{Config: r.GetConfig(), Pending: true}, nil
		},
	})
	cfg, pending, err := NewMonitor(addr, mtlstest.ID).PushConfig(context.Background(), "n1",
		&monitorv1.NodeConfig{Ports: map[string]string{"8443": "127.0.0.1:443"}})
	if err != nil || !pending || cfg.GetPorts()["8443"] != "127.0.0.1:443" {
		t.Fatalf("cfg=%+v pending=%v err=%v", cfg, pending, err)
	}
}

func TestClientNodeUnavailablePassesThrough(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ConfigFn: func(*monitorv1.GetConfigRequest) (*monitorv1.GetConfigResponse, error) {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("node unreachable over Tor"))
		},
	})
	_, err := NewMonitor(addr, mtlstest.ID).GetConfig(context.Background(), "n1")
	// A server CodeUnavailable must NOT become ErrMonitorUnreachable (the monitor answered).
	if errors.Is(err, ErrMonitorUnreachable) {
		t.Fatalf("node-unreachable should pass through, got ErrMonitorUnreachable")
	}
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeUnavailable {
		t.Fatalf("want passthrough CodeUnavailable, got %v", err)
	}
}

func TestClientMonitorDownIsUnreachable(t *testing.T) {
	_, err := NewMonitor("https://127.0.0.1:1", mtlstest.ID).GetConfig(context.Background(), "n1")
	if !errors.Is(err, ErrMonitorUnreachable) {
		t.Fatalf("transport failure should be ErrMonitorUnreachable, got %v", err)
	}
}
