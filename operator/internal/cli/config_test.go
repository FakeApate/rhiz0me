package cli

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
)

func TestMonitorConfigSetApplied(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		PushFn: func(r *monitorv1.PushConfigRequest) (*monitorv1.PushConfigResponse, error) {
			return &monitorv1.PushConfigResponse{Config: r.GetConfig(), Pending: false}, nil
		},
	})
	out := run(t, "monitor", "config", "set", "n1", "--port", "8443=127.0.0.1:443", "--monitor-addr", addr)
	if !strings.Contains(out, "applied") {
		t.Fatalf("set output: %q", out)
	}
}

func TestMonitorConfigSetPending(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		PushFn: func(r *monitorv1.PushConfigRequest) (*monitorv1.PushConfigResponse, error) {
			return &monitorv1.PushConfigResponse{Config: r.GetConfig(), Pending: true}, nil
		},
	})
	out := run(t, "monitor", "config", "set", "n1", "--port", "8443=127.0.0.1:443", "--monitor-addr", addr)
	if !strings.Contains(out, "pending") {
		t.Fatalf("set output: %q", out)
	}
}

func TestMonitorConfigSetReservedPortRejected(t *testing.T) {
	_, err := runErr(t, "monitor", "config", "set", "n1", "--port", "80=127.0.0.1:8080", "--monitor-addr", "https://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "80") {
		t.Fatalf("want reserved-port rejection before the call, got %v", err)
	}
}

func TestMonitorConfigSetNeedsFlags(t *testing.T) {
	_, err := runErr(t, "monitor", "config", "set", "n1", "--monitor-addr", "https://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "--clear") {
		t.Fatalf("empty set must require --port or --clear, got %v", err)
	}
}

func TestMonitorConfigSetClearRejectsFlags(t *testing.T) {
	_, err := runErr(t, "monitor", "config", "set", "n1", "--clear", "--port", "8443=127.0.0.1:443", "--monitor-addr", "https://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "--clear") {
		t.Fatalf("--clear with --port must be rejected before the call, got %v", err)
	}
}

func TestMonitorSysInfo(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		SysInfoFn: func(*monitorv1.GetSysInfoRequest) (*monitorv1.GetSysInfoResponse, error) {
			return &monitorv1.GetSysInfoResponse{
				Sysinfo: &monitorv1.SysInfo{UptimeS: proto.Int64(1234), MemTotalBytes: proto.Uint64(100), MemUsedBytes: proto.Uint64(42)},
			}, nil
		},
	})
	out := run(t, "monitor", "sysinfo", "n1", "--monitor-addr", addr)
	for _, want := range []string{"uptime", "20m", "cpu", "not available"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q: %q", want, out)
		}
	}
}

func TestMonitorInventory(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		InventoryFn: func(*monitorv1.GetInventoryRequest) (*monitorv1.GetInventoryResponse, error) {
			return &monitorv1.GetInventoryResponse{Inventory: &monitorv1.HostInventory{
				Mainboard: &monitorv1.HostBoard{Vendor: "ASUS", Name: "X570"}}}, nil
		},
	})
	out := run(t, "monitor", "inventory", "n1", "--monitor-addr", addr)
	if !strings.Contains(out, "ASUS X570") || !strings.Contains(out, "not available") {
		t.Fatalf("inventory output: %q", out)
	}
	if _, err := runErr(t, "monitor", "config", "set", "n1", "--inventory", "/x", "--monitor-addr", addr); err == nil ||
		!strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("--inventory: err = %v, want unknown flag", err)
	}
}
