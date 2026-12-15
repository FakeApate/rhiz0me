// Package monitortest provides a programmable in-process monitor.v1 Connect server
// for operator tests. Unset funcs return CodeUnimplemented.
package monitortest

import (
	"context"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/gen/monitor/v1/monitorv1connect"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

type Fake struct {
	monitorv1connect.UnimplementedMonitorServiceHandler
	ListFn           func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error)
	GetFn            func(*monitorv1.GetNodeRequest) (*monitorv1.GetNodeResponse, error)
	SyncFn           func(*monitorv1.GetSyncStatusRequest) (*monitorv1.GetSyncStatusResponse, error)
	EventsFn         func(*monitorv1.ListEventsRequest) (*monitorv1.ListEventsResponse, error)
	BuildsFn         func(*monitorv1.ListBuildsRequest) (*monitorv1.ListBuildsResponse, error)
	WatchTelemetryFn func(ctx context.Context, stream *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error
	WatchEventsFn    func(ctx context.Context, stream *connect.ServerStream[monitorv1.Event]) error
	WatchRosterFn    func(ctx context.Context, stream *connect.ServerStream[monitorv1.WatchRosterResponse]) error
	ConfigFn         func(*monitorv1.GetConfigRequest) (*monitorv1.GetConfigResponse, error)
	PushFn           func(*monitorv1.PushConfigRequest) (*monitorv1.PushConfigResponse, error)
	SysInfoFn        func(*monitorv1.GetSysInfoRequest) (*monitorv1.GetSysInfoResponse, error)
	InventoryFn      func(*monitorv1.GetInventoryRequest) (*monitorv1.GetInventoryResponse, error)
}

func (f *Fake) ListNodes(ctx context.Context, r *connect.Request[monitorv1.ListNodesRequest]) (*connect.Response[monitorv1.ListNodesResponse], error) {
	if f.ListFn == nil {
		return f.UnimplementedMonitorServiceHandler.ListNodes(ctx, r)
	}
	m, err := f.ListFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}
func (f *Fake) GetNode(ctx context.Context, r *connect.Request[monitorv1.GetNodeRequest]) (*connect.Response[monitorv1.GetNodeResponse], error) {
	if f.GetFn == nil {
		return f.UnimplementedMonitorServiceHandler.GetNode(ctx, r)
	}
	m, err := f.GetFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}
func (f *Fake) GetSyncStatus(ctx context.Context, r *connect.Request[monitorv1.GetSyncStatusRequest]) (*connect.Response[monitorv1.GetSyncStatusResponse], error) {
	if f.SyncFn == nil {
		return f.UnimplementedMonitorServiceHandler.GetSyncStatus(ctx, r)
	}
	m, err := f.SyncFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}
func (f *Fake) ListEvents(ctx context.Context, r *connect.Request[monitorv1.ListEventsRequest]) (*connect.Response[monitorv1.ListEventsResponse], error) {
	if f.EventsFn == nil {
		return f.UnimplementedMonitorServiceHandler.ListEvents(ctx, r)
	}
	m, err := f.EventsFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}
func (f *Fake) ListBuilds(ctx context.Context, r *connect.Request[monitorv1.ListBuildsRequest]) (*connect.Response[monitorv1.ListBuildsResponse], error) {
	if f.BuildsFn == nil {
		return f.UnimplementedMonitorServiceHandler.ListBuilds(ctx, r)
	}
	m, err := f.BuildsFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}

func (f *Fake) WatchTelemetry(ctx context.Context, r *connect.Request[monitorv1.WatchTelemetryRequest], stream *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
	if f.WatchTelemetryFn == nil {
		return f.UnimplementedMonitorServiceHandler.WatchTelemetry(ctx, r, stream)
	}
	return f.WatchTelemetryFn(ctx, stream)
}

func (f *Fake) WatchEvents(ctx context.Context, r *connect.Request[monitorv1.WatchEventsRequest], stream *connect.ServerStream[monitorv1.Event]) error {
	if f.WatchEventsFn == nil {
		return f.UnimplementedMonitorServiceHandler.WatchEvents(ctx, r, stream)
	}
	return f.WatchEventsFn(ctx, stream)
}

func (f *Fake) WatchRoster(ctx context.Context, r *connect.Request[monitorv1.WatchRosterRequest], stream *connect.ServerStream[monitorv1.WatchRosterResponse]) error {
	if f.WatchRosterFn == nil {
		return f.UnimplementedMonitorServiceHandler.WatchRoster(ctx, r, stream)
	}
	return f.WatchRosterFn(ctx, stream)
}

func (f *Fake) GetConfig(ctx context.Context, r *connect.Request[monitorv1.GetConfigRequest]) (*connect.Response[monitorv1.GetConfigResponse], error) {
	if f.ConfigFn == nil {
		return f.UnimplementedMonitorServiceHandler.GetConfig(ctx, r)
	}
	m, err := f.ConfigFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}
func (f *Fake) PushConfig(ctx context.Context, r *connect.Request[monitorv1.PushConfigRequest]) (*connect.Response[monitorv1.PushConfigResponse], error) {
	if f.PushFn == nil {
		return f.UnimplementedMonitorServiceHandler.PushConfig(ctx, r)
	}
	m, err := f.PushFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}
func (f *Fake) GetSysInfo(ctx context.Context, r *connect.Request[monitorv1.GetSysInfoRequest]) (*connect.Response[monitorv1.GetSysInfoResponse], error) {
	if f.SysInfoFn == nil {
		return f.UnimplementedMonitorServiceHandler.GetSysInfo(ctx, r)
	}
	m, err := f.SysInfoFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}

func (f *Fake) GetInventory(ctx context.Context, r *connect.Request[monitorv1.GetInventoryRequest]) (*connect.Response[monitorv1.GetInventoryResponse], error) {
	if f.InventoryFn == nil {
		return f.UnimplementedMonitorServiceHandler.GetInventory(ctx, r)
	}
	m, err := f.InventoryFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}

// Start mounts f on a pinned-mTLS test server (see mtlstest.ID) and returns its https base URL.
func Start(t *testing.T, f *Fake) string {
	t.Helper()
	mux := http.NewServeMux()
	path, h := monitorv1connect.NewMonitorServiceHandler(f)
	mux.Handle(path, h)
	return mtlstest.Start(t, mux)
}
