package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/gen/monitor/v1/monitorv1connect"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/probe"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

// stubController is a programmable NodeController for the handler-mapping tests.
type stubController struct {
	getCfg  func(string) (model.NodeConfig, error)
	apply   func(string, model.NodeConfig) (probe.ApplyResult, error)
	sysinfo func(string) (model.SysInfo, error)
	inv     func(string) (model.HostInventory, error)
}

func (s stubController) GetConfig(_ context.Context, id string) (model.NodeConfig, error) {
	return s.getCfg(id)
}
func (s stubController) ApplyDesired(_ context.Context, id string, c model.NodeConfig) (probe.ApplyResult, error) {
	return s.apply(id, c)
}
func (s stubController) GetSysInfo(_ context.Context, id string) (model.SysInfo, error) {
	return s.sysinfo(id)
}
func (s stubController) GetInventory(_ context.Context, id string) (model.HostInventory, error) {
	return s.inv(id)
}

func controlClient(t *testing.T, ctrl NodeController) monitorv1connect.MonitorServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	path, h := monitorv1connect.NewMonitorServiceHandler(NewMonitorServer(openTestStore(t), true).WithControl(ctrl, nil))
	mux.Handle(path, h)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return monitorv1connect.NewMonitorServiceClient(http.DefaultClient, ts.URL)
}

func TestGetConfigOK(t *testing.T) {
	c := controlClient(t, stubController{getCfg: func(string) (model.NodeConfig, error) {
		return model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000"}}, nil
	}})
	resp, err := c.GetConfig(context.Background(), connect.NewRequest(&monitorv1.GetConfigRequest{Id: "n1"}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Msg.GetConfig().GetPorts()["8080"] != "127.0.0.1:3000" {
		t.Fatalf("config = %+v", resp.Msg.GetConfig())
	}
}

func TestPushConfigPending(t *testing.T) {
	c := controlClient(t, stubController{apply: func(_ string, cfg model.NodeConfig) (probe.ApplyResult, error) {
		return probe.ApplyResult{Config: cfg, Pending: true}, nil // node offline -> saved as intent
	}})
	resp, err := c.PushConfig(context.Background(), connect.NewRequest(&monitorv1.PushConfigRequest{
		Id: "n1", Config: &monitorv1.NodeConfig{Ports: map[string]string{"8443": "127.0.0.1:443"}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Msg.GetPending() || resp.Msg.GetConfig().GetPorts()["8443"] != "127.0.0.1:443" {
		t.Fatalf("resp = %+v", resp.Msg)
	}
}

func TestPushConfigInvalidArgument(t *testing.T) {
	c := controlClient(t, stubController{apply: func(string, model.NodeConfig) (probe.ApplyResult, error) {
		return probe.ApplyResult{}, probe.ErrInvalidConfig
	}})
	_, err := c.PushConfig(context.Background(), connect.NewRequest(&monitorv1.PushConfigRequest{Id: "n1"}))
	assertCode(t, err, connect.CodeInvalidArgument)
}

func TestPushConfigNodeRejected(t *testing.T) {
	c := controlClient(t, stubController{apply: func(string, model.NodeConfig) (probe.ApplyResult, error) {
		return probe.ApplyResult{}, &probe.NodeRejected{Status: 400, Body: "bad target"}
	}})
	_, err := c.PushConfig(context.Background(), connect.NewRequest(&monitorv1.PushConfigRequest{Id: "n1"}))
	assertCode(t, err, connect.CodeFailedPrecondition)
}

func TestGetConfigNodeUnreachable(t *testing.T) {
	c := controlClient(t, stubController{getCfg: func(string) (model.NodeConfig, error) {
		return model.NodeConfig{}, probe.ErrNodeUnreachable
	}})
	_, err := c.GetConfig(context.Background(), connect.NewRequest(&monitorv1.GetConfigRequest{Id: "n1"}))
	assertCode(t, err, connect.CodeUnavailable)
}

func TestGetConfigNotFound(t *testing.T) {
	c := controlClient(t, stubController{getCfg: func(string) (model.NodeConfig, error) {
		return model.NodeConfig{}, store.ErrNotFound
	}})
	_, err := c.GetConfig(context.Background(), connect.NewRequest(&monitorv1.GetConfigRequest{Id: "ghost"}))
	assertCode(t, err, connect.CodeNotFound)
}

func TestGetSysInfo(t *testing.T) {
	uptime := int64(1234)
	c := controlClient(t, stubController{sysinfo: func(string) (model.SysInfo, error) {
		return model.SysInfo{User: "node", OnionStatus: "running", HostStats: model.HostStats{UptimeS: &uptime}}, nil
	}})
	resp, err := c.GetSysInfo(context.Background(), connect.NewRequest(&monitorv1.GetSysInfoRequest{Id: "n1"}))
	if err != nil {
		t.Fatal(err)
	}
	if si := resp.Msg.GetSysinfo(); si.GetUptimeS() != 1234 || si.GetUser() != "node" || si.GetOnionStatus() != "running" || si.Load1 != nil {
		t.Fatalf("sysinfo = %+v", si)
	}
}

func TestGetInventory(t *testing.T) {
	threads := uint64(16)
	c := controlClient(t, stubController{inv: func(string) (model.HostInventory, error) {
		return model.HostInventory{
			OS:         model.HostOS{Name: "Fedora", Version: "44", Kernel: "7.3", Arch: "x86_64"},
			CPU:        model.HostCPU{Model: "Ryzen", Threads: &threads},
			Mainboard:  model.HostBoard{Vendor: "ASUS", Name: "X570", Version: "1", Serial: "s1"},
			Product:    model.HostBoard{Name: "Tower"},
			Disks:      []model.HostDisk{{Device: "/dev/sda1", MountPoint: "/", FileSystem: "ext4", Kind: "ssd", Removable: true, TotalBytes: 9, AvailableBytes: 4}},
			Interfaces: []model.HostInterface{{Name: "eth0", MAC: "02:00:00:00:00:01"}},
		}, nil
	}})
	resp, err := c.GetInventory(context.Background(), connect.NewRequest(&monitorv1.GetInventoryRequest{Id: "n1"}))
	if err != nil {
		t.Fatal(err)
	}
	want := &monitorv1.HostInventory{
		Os:         &monitorv1.HostOs{Name: "Fedora", Version: "44", Kernel: "7.3", Arch: "x86_64"},
		Cpu:        &monitorv1.HostCpu{Model: "Ryzen", Threads: &threads},
		Mainboard:  &monitorv1.HostBoard{Vendor: "ASUS", Name: "X570", Version: "1", Serial: "s1"},
		Product:    &monitorv1.HostBoard{Name: "Tower"},
		Disks:      []*monitorv1.HostDisk{{Device: "/dev/sda1", MountPoint: "/", FileSystem: "ext4", Kind: "ssd", Removable: true, TotalBytes: 9, AvailableBytes: 4}},
		Interfaces: []*monitorv1.HostInterface{{Name: "eth0", Mac: "02:00:00:00:00:01"}},
	}
	if got := resp.Msg.GetInventory(); got.String() != want.String() {
		t.Fatalf("inventory = %v\nwant %v", got, want)
	}
}

func TestGetInventoryFromOlderNode(t *testing.T) {
	c := controlClient(t, stubController{inv: func(string) (model.HostInventory, error) {
		return model.HostInventory{}, model.ErrNoInventory
	}})
	_, err := c.GetInventory(context.Background(), connect.NewRequest(&monitorv1.GetInventoryRequest{Id: "n1"}))
	assertCode(t, err, connect.CodeFailedPrecondition)
	if !strings.Contains(err.Error(), "mint it again") {
		t.Fatalf("err = %v", err)
	}
}

func TestControlUnconfiguredIsUnimplemented(t *testing.T) {
	mux := http.NewServeMux()
	path, h := monitorv1connect.NewMonitorServiceHandler(NewMonitorServer(openTestStore(t), true)) // no WithControl
	mux.Handle(path, h)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	client := monitorv1connect.NewMonitorServiceClient(http.DefaultClient, ts.URL)
	_, err := client.GetConfig(context.Background(), connect.NewRequest(&monitorv1.GetConfigRequest{Id: "n1"}))
	assertCode(t, err, connect.CodeUnimplemented)
}

func assertCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != want {
		t.Fatalf("want %v, got %v", want, err)
	}
}
