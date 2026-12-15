package gateway

// monitor.v1 node control: GetConfig / PushConfig / GetSysInfo / GetInventory, thin pass-throughs
// to probe.Controller (config read/push + host facts over Tor).

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/probe"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

type NodeController interface {
	GetConfig(ctx context.Context, id string) (model.NodeConfig, error)
	ApplyDesired(ctx context.Context, id string, cfg model.NodeConfig) (probe.ApplyResult, error)
	GetSysInfo(ctx context.Context, id string) (model.SysInfo, error)
	GetInventory(ctx context.Context, id string) (model.HostInventory, error)
}

func (m *MonitorServer) WithControl(ctrl NodeController, rec *hub.Recorder) *MonitorServer {
	m.ctrl = ctrl
	m.rec = rec
	return m
}

func (m *MonitorServer) GetConfig(ctx context.Context, req *connect.Request[monitorv1.GetConfigRequest]) (*connect.Response[monitorv1.GetConfigResponse], error) {
	if m.ctrl == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("node control not configured"))
	}
	cfg, err := m.ctrl.GetConfig(ctx, req.Msg.GetId())
	if err != nil {
		return nil, controlErr(err)
	}
	// Best-effort cache refresh: the live read already succeeded.
	_ = m.store.RecordConfig(ctx, req.Msg.GetId(), cfg)
	return connect.NewResponse(&monitorv1.GetConfigResponse{Config: nodeConfigToProto(cfg)}), nil
}

func (m *MonitorServer) PushConfig(ctx context.Context, req *connect.Request[monitorv1.PushConfigRequest]) (*connect.Response[monitorv1.PushConfigResponse], error) {
	if m.ctrl == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("node control not configured"))
	}
	id := req.Msg.GetId()
	cfg := model.NodeConfig{Ports: req.Msg.GetConfig().GetPorts(), Inventory: req.Msg.GetConfig().GetInventory()}
	res, err := m.ctrl.ApplyDesired(ctx, id, cfg)
	if err != nil {
		return nil, controlErr(err)
	}
	if !res.Pending && m.rec != nil {
		m.rec.Record(ctx, model.Event{
			Type: model.EvConfigPushed, NodeID: id, Severity: model.SevInfo,
			Message: "config pushed", Data: model.DataJSON(map[string]int{"ports": len(res.Config.Ports)}),
		})
	}
	return connect.NewResponse(&monitorv1.PushConfigResponse{Config: nodeConfigToProto(res.Config), Pending: res.Pending}), nil
}

func (m *MonitorServer) GetSysInfo(ctx context.Context, req *connect.Request[monitorv1.GetSysInfoRequest]) (*connect.Response[monitorv1.GetSysInfoResponse], error) {
	if m.ctrl == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("node control not configured"))
	}
	si, err := m.ctrl.GetSysInfo(ctx, req.Msg.GetId())
	if err != nil {
		return nil, controlErr(err)
	}
	return connect.NewResponse(&monitorv1.GetSysInfoResponse{Sysinfo: sysInfoToProto(&si)}), nil
}

func (m *MonitorServer) GetInventory(ctx context.Context, req *connect.Request[monitorv1.GetInventoryRequest]) (*connect.Response[monitorv1.GetInventoryResponse], error) {
	if m.ctrl == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("node control not configured"))
	}
	inv, err := m.ctrl.GetInventory(ctx, req.Msg.GetId())
	if err != nil {
		return nil, controlErr(err)
	}
	return connect.NewResponse(&monitorv1.GetInventoryResponse{Inventory: inventoryToProto(inv)}), nil
}

func inventoryToProto(inv model.HostInventory) *monitorv1.HostInventory {
	board := func(b model.HostBoard) *monitorv1.HostBoard {
		return &monitorv1.HostBoard{Vendor: b.Vendor, Name: b.Name, Version: b.Version, Serial: b.Serial}
	}
	out := &monitorv1.HostInventory{
		Os:            &monitorv1.HostOs{Name: inv.OS.Name, Version: inv.OS.Version, Kernel: inv.OS.Kernel, Arch: inv.OS.Arch},
		Cpu:           &monitorv1.HostCpu{Model: inv.CPU.Model, Cores: inv.CPU.Cores, Threads: inv.CPU.Threads},
		MemTotalBytes: inv.MemTotalBytes,
		Mainboard:     board(inv.Mainboard),
		Product:       board(inv.Product),
	}
	for _, d := range inv.Disks {
		out.Disks = append(out.Disks, &monitorv1.HostDisk{
			Device: d.Device, MountPoint: d.MountPoint, FileSystem: d.FileSystem, Kind: d.Kind,
			Removable: d.Removable, TotalBytes: d.TotalBytes, AvailableBytes: d.AvailableBytes,
		})
	}
	for _, n := range inv.Interfaces {
		out.Interfaces = append(out.Interfaces, &monitorv1.HostInterface{Name: n.Name, Mac: n.MAC})
	}
	return out
}

func controlErr(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, errors.New("node not found"))
	case errors.Is(err, probe.ErrNodeUnreachable):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, model.ErrNoInventory):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, probe.ErrInvalidConfig):
		return connect.NewError(connect.CodeInvalidArgument, err)
	default:
		var nr *probe.NodeRejected
		if errors.As(err, &nr) {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("node rejected request: "+nr.Body))
		}
		return connect.NewError(connect.CodeInternal, err)
	}
}
