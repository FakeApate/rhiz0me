package gateway

// monitor.v1 live streams: WatchTelemetry and WatchEvents, fed by the in-process
// hubs the prober and recorder publish to.

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// TelemetrySource provides the initial reachability snapshot a freshly connected
// WatchTelemetry subscriber receives before live deltas start arriving.
type TelemetrySource func() []hub.TelemetryEvent

// WithStreams wires the live-stream dependencies (telemetry hub, snapshot source,
// event hub) onto the server and returns it, so main.go can chain it after
// NewMonitorServer. Any nil dep makes the matching stream return Unimplemented.
func (m *MonitorServer) WithStreams(tel *hub.Hub, snapshot TelemetrySource, events *hub.EventHub) *MonitorServer {
	m.tel = tel
	m.snapshot = snapshot
	m.events = events
	return m
}

func (m *MonitorServer) WatchTelemetry(ctx context.Context, _ *connect.Request[monitorv1.WatchTelemetryRequest], stream *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
	if m.tel == nil {
		return connect.NewError(connect.CodeUnimplemented, errors.New("telemetry stream not configured"))
	}
	// Subscribe before sending the snapshot so no live sample is dropped in the gap.
	ch := m.tel.Subscribe()
	defer m.tel.Unsubscribe(ch)

	if m.snapshot != nil {
		var samples []*monitorv1.TelemetrySample
		for _, ev := range m.snapshot() {
			samples = append(samples, telemetryToSample(ev))
		}
		if err := stream.Send(&monitorv1.WatchTelemetryResponse{
			Kind: &monitorv1.WatchTelemetryResponse_Snapshot{Snapshot: &monitorv1.TelemetrySnapshot{Samples: samples}},
		}); err != nil {
			return err
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-ch:
			if !ok {
				return nil
			}
			if err := stream.Send(&monitorv1.WatchTelemetryResponse{
				Kind: &monitorv1.WatchTelemetryResponse_Sample{Sample: telemetryToSample(ev)},
			}); err != nil {
				return err
			}
		}
	}
}

func (m *MonitorServer) WatchEvents(ctx context.Context, _ *connect.Request[monitorv1.WatchEventsRequest], stream *connect.ServerStream[monitorv1.Event]) error {
	if m.events == nil {
		return connect.NewError(connect.CodeUnimplemented, errors.New("events stream not configured"))
	}
	ch := m.events.Subscribe()
	defer m.events.Unsubscribe(ch)
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-ch:
			if !ok {
				return nil
			}
			if err := stream.Send(eventToProto(ev)); err != nil {
				return err
			}
		}
	}
}

// WithRoster wires the roster hub onto the server so WatchRoster can fan deltas. A nil
// hub makes WatchRoster return Unimplemented.
func (m *MonitorServer) WithRoster(roster *hub.RosterHub) *MonitorServer {
	m.roster = roster
	return m
}

func (m *MonitorServer) WatchRoster(ctx context.Context, _ *connect.Request[monitorv1.WatchRosterRequest], stream *connect.ServerStream[monitorv1.WatchRosterResponse]) error {
	if m.roster == nil {
		return connect.NewError(connect.CodeUnimplemented, errors.New("roster stream not configured"))
	}
	// Subscribe before sending the snapshot so no delta is dropped in the gap.
	ch := m.roster.Subscribe()
	defer m.roster.Unsubscribe(ch)

	nodes, err := m.rosterSnapshot(ctx)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	if err := stream.Send(&monitorv1.WatchRosterResponse{
		Kind: &monitorv1.WatchRosterResponse_Snapshot{Snapshot: &monitorv1.RosterSnapshot{Nodes: nodes}},
	}); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-ch:
			if !ok {
				return nil
			}
			frame, err := m.rosterChangeFrame(ctx, d)
			if err != nil {
				// The node vanished between the delta and the read; skip it. The next
				// snapshot (on reconnect) reconciles membership.
				continue
			}
			if err := stream.Send(frame); err != nil {
				return err
			}
		}
	}
}

// rosterChangeFrame builds the change frame for a delta. ADDED/UPDATED re-read the node
// from the store so the frame carries current state; REMOVED carries only the id.
func (m *MonitorServer) rosterChangeFrame(ctx context.Context, d model.RosterDelta) (*monitorv1.WatchRosterResponse, error) {
	change := &monitorv1.RosterChange{Id: d.ID, Kind: rosterKindToProto(d.Kind)}
	if d.Kind != model.RosterRemoved {
		n, err := m.nodeProto(ctx, d.ID)
		if err != nil {
			return nil, err
		}
		change.Node = n
	}
	return &monitorv1.WatchRosterResponse{Kind: &monitorv1.WatchRosterResponse_Change{Change: change}}, nil
}

func rosterKindToProto(k model.RosterChangeKind) monitorv1.ChangeKind {
	switch k {
	case model.RosterAdded:
		return monitorv1.ChangeKind_CHANGE_KIND_ADDED
	case model.RosterUpdated:
		return monitorv1.ChangeKind_CHANGE_KIND_UPDATED
	case model.RosterRemoved:
		return monitorv1.ChangeKind_CHANGE_KIND_REMOVED
	default:
		return monitorv1.ChangeKind_CHANGE_KIND_UNSPECIFIED
	}
}

// telemetryToSample maps the internal hub event to the proto sample.
func telemetryToSample(ev hub.TelemetryEvent) *monitorv1.TelemetrySample {
	return &monitorv1.TelemetrySample{
		Id:           ev.ID,
		Reachability: reachabilityFromString(ev.Reachability),
		RttMs:        ev.RTTMs,
		CheckedAt:    ev.CheckedAt,
	}
}

func reachabilityFromString(s string) monitorv1.Reachability {
	switch s {
	case "reachable":
		return monitorv1.Reachability_REACHABILITY_REACHABLE
	case "unreachable":
		return monitorv1.Reachability_REACHABILITY_UNREACHABLE
	default:
		return monitorv1.Reachability_REACHABILITY_UNKNOWN
	}
}

// eventToProto maps a stored event to the proto Event (shared with ListEvents).
func eventToProto(e model.Event) *monitorv1.Event {
	return &monitorv1.Event{
		Id: e.ID, Ts: e.Ts, Type: e.Type, NodeId: e.NodeID,
		Severity: e.Severity, Message: e.Message, Data: string(e.Data),
	}
}
