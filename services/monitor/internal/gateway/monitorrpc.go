package gateway

// The monitor.v1 read seam: the operator's monitoring and control view, served from
// the local mirror and the live hubs.

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/gen"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

// MonitorServer implements monitor.v1.MonitorService over the fleet mirror.
type MonitorServer struct {
	store             store.Store
	factoryConfigured bool

	tel      *hub.Hub
	snapshot TelemetrySource
	events   *hub.EventHub
	roster   *hub.RosterHub

	ctrl NodeController
	rec  *hub.Recorder
}

func NewMonitorServer(s store.Store, factoryConfigured bool) *MonitorServer {
	return &MonitorServer{store: s, factoryConfigured: factoryConfigured}
}

func (m *MonitorServer) ListNodes(ctx context.Context, _ *connect.Request[monitorv1.ListNodesRequest]) (*connect.Response[monitorv1.ListNodesResponse], error) {
	nodes, err := m.rosterSnapshot(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&monitorv1.ListNodesResponse{Nodes: nodes}), nil
}

func (m *MonitorServer) rosterSnapshot(ctx context.Context) ([]*monitorv1.Node, error) {
	recs, err := m.store.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	samples, err := m.store.LatestSamples(ctx)
	if err != nil {
		return nil, err
	}
	configs, err := m.store.LatestConfigs(ctx)
	if err != nil {
		return nil, err
	}
	desired, err := m.store.AllDesired(ctx)
	if err != nil {
		return nil, err
	}
	sysinfos, err := m.store.LatestSysInfo(ctx)
	if err != nil {
		return nil, err
	}

	var out []*monitorv1.Node
	for _, r := range recs {
		id := string(r.ID)
		var h *model.HealthSample
		if s, ok := samples[id]; ok {
			h = &s
		}
		var cfg *model.NodeConfig
		if c, ok := configs[id]; ok {
			cfg = &c
		}
		var d *store.DesiredConfig
		if dc, ok := desired[id]; ok {
			d = &dc
		}
		var si *model.SysInfo
		if s, ok := sysinfos[id]; ok {
			si = &s
		}
		out = append(out, nodeToProto(r, h, cfg, d, si))
	}
	return out, nil
}

func (m *MonitorServer) GetNode(ctx context.Context, req *connect.Request[monitorv1.GetNodeRequest]) (*connect.Response[monitorv1.GetNodeResponse], error) {
	n, err := m.nodeProto(ctx, req.Msg.GetId())
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("node not found"))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&monitorv1.GetNodeResponse{Node: n}), nil
}

func (m *MonitorServer) nodeProto(ctx context.Context, id string) (*monitorv1.Node, error) {
	r, err := m.store.GetNode(ctx, id)
	if err != nil {
		return nil, err
	}
	var h *model.HealthSample
	if s, ok, serr := m.store.LatestSample(ctx, id); serr == nil && ok {
		h = &s
	}
	var cfg *model.NodeConfig
	if c, ok, cerr := m.store.ConfigFor(ctx, id); cerr == nil && ok {
		cfg = &c
	}
	var d *store.DesiredConfig
	if dc, ok, derr := m.store.DesiredConfig(ctx, id); derr == nil && ok {
		d = &dc
	}
	var si *model.SysInfo
	if s, ok, serr := m.store.SysInfoFor(ctx, id); serr == nil && ok {
		si = &s
	}
	return nodeToProto(r, h, cfg, d, si), nil
}

func (m *MonitorServer) GetSyncStatus(ctx context.Context, _ *connect.Request[monitorv1.GetSyncStatusRequest]) (*connect.Response[monitorv1.GetSyncStatusResponse], error) {
	st, err := m.store.SyncStatus(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&monitorv1.GetSyncStatusResponse{
		FactoryConfigured: m.factoryConfigured,
		Cursor:            st.Cursor,
		LastSyncedAt:      st.LastSyncAt,
		LastError:         st.LastError,
	}), nil
}

func (m *MonitorServer) ListEvents(ctx context.Context, req *connect.Request[monitorv1.ListEventsRequest]) (*connect.Response[monitorv1.ListEventsResponse], error) {
	events, cursor, err := m.store.ListEvents(ctx, req.Msg.GetSince(), int(req.Msg.GetLimit()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := &monitorv1.ListEventsResponse{Cursor: cursor}
	for _, e := range events {
		out.Events = append(out.Events, eventToProto(e))
	}
	return connect.NewResponse(out), nil
}

func (m *MonitorServer) ListBuilds(ctx context.Context, _ *connect.Request[monitorv1.ListBuildsRequest]) (*connect.Response[monitorv1.ListBuildsResponse], error) {
	builds, err := m.store.ListBuilds(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := &monitorv1.ListBuildsResponse{}
	for _, b := range builds {
		out.Builds = append(out.Builds, &monitorv1.Build{
			JobId: b.JobID, NodeId: b.NodeID, State: b.State,
			StartedAt: b.StartedAt, FinishedAt: b.FinishedAt, Error: b.Error,
		})
	}
	return connect.NewResponse(out), nil
}

func nodeToProto(r model.NodeRecord, h *model.HealthSample, cfg *model.NodeConfig, desired *store.DesiredConfig, si *model.SysInfo) *monitorv1.Node {
	n := &monitorv1.Node{
		Record:       recProvisioningToProto(r.ProvisioningRecord),
		SyncedAt:     r.SyncedAt,
		Reachability: monitorv1.Reachability_REACHABILITY_UNKNOWN,
	}
	if h != nil {
		n.Reachability = monitorv1.Reachability_REACHABILITY_UNREACHABLE
		if h.Reachable {
			n.Reachability = monitorv1.Reachability_REACHABILITY_REACHABLE
		}
		n.RttMs = h.RTTMs
		n.LastChecked = h.CheckedAt
	}
	if cfg != nil {
		n.Config = nodeConfigToProto(*cfg)
	}
	if desired != nil {
		d := model.NodeConfig{Ports: desired.Ports, Inventory: desired.Inventory}
		n.Desired = nodeConfigToProto(d)
		n.ConfigError = desired.LastError
		n.Pending = cfg == nil || !sameConfig(d, *cfg)
	}
	if si != nil {
		n.Sysinfo = sysInfoToProto(si)
	}
	return n
}

func nodeConfigToProto(c model.NodeConfig) *monitorv1.NodeConfig {
	return &monitorv1.NodeConfig{Ports: c.Ports, Inventory: c.Inventory}
}

func sysInfoToProto(si *model.SysInfo) *monitorv1.SysInfo {
	if si == nil {
		return nil
	}
	out := &monitorv1.SysInfo{
		UptimeS: si.UptimeS, CpuUsedPct: si.CPUUsedPct,
		Load1: si.Load1, Load5: si.Load5, Load15: si.Load15,
		MemTotalBytes: si.MemTotalBytes, MemUsedBytes: si.MemUsedBytes,
		SwapTotalBytes: si.SwapTotalBytes, SwapUsedBytes: si.SwapUsedBytes,
		User: si.User,
	}
	for _, t := range si.Temperatures {
		out.Temperatures = append(out.Temperatures, &monitorv1.Temperature{Label: t.Label, Celsius: t.Celsius})
	}
	return out
}

func recProvisioningToProto(r gen.ProvisioningRecord) *factoryv1.ProvisioningRecord {
	pr := &factoryv1.ProvisioningRecord{
		Id:              string(r.ID),
		ContractVersion: int32(r.ContractVersion),
		Lifecycle:       recLifecycleToProto(string(r.Lifecycle)),
		OnionUrl:        string(r.OnionURL),
		MgmtPort:        int32(r.MgmtPort),
		ControlPath:     r.ControlPath,
		BinarySha256:    string(r.BinarySHA256),
		ManifestSha256:  string(r.ManifestSHA256),
		MintedAt:        string(r.MintedAt),
	}
	if r.RevokedAt != nil {
		v := string(*r.RevokedAt)
		pr.RevokedAt = &v
	}
	if r.Arch != nil {
		a := recArchToProto(string(*r.Arch))
		pr.Arch = &a
	}
	if r.Profile != nil {
		p := recProfileToProto(string(*r.Profile))
		pr.Profile = &p
	}
	if r.Platform != nil {
		pl := recPlatformToProto(string(*r.Platform))
		pr.Platform = &pl
	}
	return pr
}

func recLifecycleToProto(s string) factoryv1.Lifecycle {
	switch s {
	case "active":
		return factoryv1.Lifecycle_LIFECYCLE_ACTIVE
	case "revoked":
		return factoryv1.Lifecycle_LIFECYCLE_REVOKED
	default:
		return factoryv1.Lifecycle_LIFECYCLE_UNSPECIFIED
	}
}

func recArchToProto(s string) factoryv1.Arch {
	if s == "armv6l" {
		return factoryv1.Arch_ARCH_ARMV6L
	}
	return factoryv1.Arch_ARCH_X86_64
}

func recProfileToProto(s string) factoryv1.Profile {
	if s == "debug" {
		return factoryv1.Profile_PROFILE_DEBUG
	}
	return factoryv1.Profile_PROFILE_PROD
}

func recPlatformToProto(_ string) factoryv1.Platform { return factoryv1.Platform_PLATFORM_LINUX }
