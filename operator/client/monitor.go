package client

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/gen/monitor/v1/monitorv1connect"
	"github.com/fakeapate/rhiz0me/operator/internal/identity"
)

// ErrMonitorUnreachable is returned when the monitor cannot be reached.
var ErrMonitorUnreachable = errors.New("monitor unreachable")

// MonitorClient is the operator's read client for monitor.v1.
type MonitorClient struct {
	rpc          monitorv1connect.MonitorServiceClient
	addr         string
	streamBuffer int
}

// NewMonitor builds a read client for the monitor at addr over pinned mTLS with id. Options tune the
// server-stream buffer and the unary RPC timeout (WithStreamBuffer/WithTimeout); the
// defaults preserve prior behaviour.
func NewMonitor(addr string, id identity.Identity, opts ...Option) *MonitorClient {
	o := resolveOptions(opts)
	return &MonitorClient{
		rpc:          monitorv1connect.NewMonitorServiceClient(httpClient(id, "monitor", id.MonitorPub), addr, o.connectOptions()...),
		addr:         addr,
		streamBuffer: o.streamBuffer,
	}
}

func (c *MonitorClient) Addr() string { return c.addr }

// wrapMon maps a connect error. CodeNotFound -> ErrNotFound. A transport failure
// (CodeUnavailable wrapping a net.Error: the monitor is unreachable) ->
// ErrMonitorUnreachable. Every other server-returned code passes through with its
// message, so a node-level Unavailable/FailedPrecondition from the control RPCs
// reads as itself rather than "monitor unreachable".
func wrapMon(err error) error {
	if err == nil {
		return nil
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		if ce.Code() == connect.CodeNotFound {
			return ErrNotFound
		}
		// connect synthesizes a transport failure (connection refused, DNS, etc.)
		// as a client-side CodeUnavailable; a node-level CodeUnavailable from the
		// control RPCs arrives as a wire error (returned by the monitor). Only the
		// client-synthesized one means the monitor itself is unreachable.
		if ce.Code() == connect.CodeUnavailable && !connect.IsWireError(err) {
			return errors.Join(ErrMonitorUnreachable, err)
		}
		return err
	}
	return errors.Join(ErrMonitorUnreachable, err)
}

func (c *MonitorClient) ListNodes(ctx context.Context) ([]*monitorv1.Node, error) {
	resp, err := c.rpc.ListNodes(ctx, connect.NewRequest(&monitorv1.ListNodesRequest{}))
	if err != nil {
		return nil, wrapMon(err)
	}
	return resp.Msg.GetNodes(), nil
}

func (c *MonitorClient) GetNode(ctx context.Context, id string) (*monitorv1.Node, error) {
	resp, err := c.rpc.GetNode(ctx, connect.NewRequest(&monitorv1.GetNodeRequest{Id: id}))
	if err != nil {
		return nil, wrapMon(err)
	}
	return resp.Msg.GetNode(), nil
}

func (c *MonitorClient) SyncStatus(ctx context.Context) (*monitorv1.GetSyncStatusResponse, error) {
	resp, err := c.rpc.GetSyncStatus(ctx, connect.NewRequest(&monitorv1.GetSyncStatusRequest{}))
	if err != nil {
		return nil, wrapMon(err)
	}
	return resp.Msg, nil
}

func (c *MonitorClient) ListEvents(ctx context.Context, since int64, limit int32) ([]*monitorv1.Event, int64, error) {
	resp, err := c.rpc.ListEvents(ctx, connect.NewRequest(&monitorv1.ListEventsRequest{Since: since, Limit: limit}))
	if err != nil {
		return nil, 0, wrapMon(err)
	}
	return resp.Msg.GetEvents(), resp.Msg.GetCursor(), nil
}

func (c *MonitorClient) ListBuilds(ctx context.Context) ([]*monitorv1.Build, error) {
	resp, err := c.rpc.ListBuilds(ctx, connect.NewRequest(&monitorv1.ListBuildsRequest{}))
	if err != nil {
		return nil, wrapMon(err)
	}
	return resp.Msg.GetBuilds(), nil
}

// streamChan drains a connect server-stream into a buffered channel, returning the
// channel and a wait func that blocks until the stream goroutine finishes and yields its
// terminal error (nil on a clean end or ctx cancel). It lets a consumer tell a real
// stream failure from a clean close instead of treating every close the same.
func streamChan[T any](ctx context.Context, stream *connect.ServerStreamForClient[T], buf int) (<-chan *T, func() error) {
	out := make(chan *T, buf)
	var streamErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(out)
		for stream.Receive() {
			select {
			case out <- stream.Msg():
			case <-ctx.Done():
				return
			}
		}
		streamErr = wrapMon(stream.Err())
	}()
	return out, func() error { <-done; return streamErr }
}

// StreamFatal reports whether a terminal stream error is one that reconnecting cannot
// fix, so a watch loop stops instead of spinning. Only Unimplemented qualifies (the
// monitor does not serve this seam); every other code, including transient server errors
// and an unreachable monitor, stays retryable so the console keeps reconnecting.
func StreamFatal(err error) bool {
	if err == nil {
		return false
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Code() == connect.CodeUnimplemented
	}
	return false
}

// WatchTelemetry streams live reachability. The data channel delivers the initial
// snapshot frame then one frame per probe result, and closes when the stream ends. The
// wait func then yields the terminal error (nil on a clean end or ctx cancel).
func (c *MonitorClient) WatchTelemetry(ctx context.Context) (<-chan *monitorv1.WatchTelemetryResponse, func() error, error) {
	stream, err := c.rpc.WatchTelemetry(ctx, connect.NewRequest(&monitorv1.WatchTelemetryRequest{}))
	if err != nil {
		return nil, nil, wrapMon(err)
	}
	ch, wait := streamChan(ctx, stream, c.streamBuffer)
	return ch, wait, nil
}

// WatchEvents streams live audit events; see WatchTelemetry for the channel/wait shape.
func (c *MonitorClient) WatchEvents(ctx context.Context) (<-chan *monitorv1.Event, func() error, error) {
	stream, err := c.rpc.WatchEvents(ctx, connect.NewRequest(&monitorv1.WatchEventsRequest{}))
	if err != nil {
		return nil, nil, wrapMon(err)
	}
	ch, wait := streamChan(ctx, stream, c.streamBuffer)
	return ch, wait, nil
}

// WatchRoster streams live roster changes; see WatchTelemetry for the channel/wait shape.
func (c *MonitorClient) WatchRoster(ctx context.Context) (<-chan *monitorv1.WatchRosterResponse, func() error, error) {
	stream, err := c.rpc.WatchRoster(ctx, connect.NewRequest(&monitorv1.WatchRosterRequest{}))
	if err != nil {
		return nil, nil, wrapMon(err)
	}
	ch, wait := streamChan(ctx, stream, c.streamBuffer)
	return ch, wait, nil
}

func (c *MonitorClient) GetConfig(ctx context.Context, id string) (*monitorv1.NodeConfig, error) {
	resp, err := c.rpc.GetConfig(ctx, connect.NewRequest(&monitorv1.GetConfigRequest{Id: id}))
	if err != nil {
		return nil, wrapMon(err)
	}
	return resp.Msg.GetConfig(), nil
}

func (c *MonitorClient) PushConfig(ctx context.Context, id string, cfg *monitorv1.NodeConfig) (*monitorv1.NodeConfig, bool, error) {
	resp, err := c.rpc.PushConfig(ctx, connect.NewRequest(&monitorv1.PushConfigRequest{Id: id, Config: cfg}))
	if err != nil {
		return nil, false, wrapMon(err)
	}
	return resp.Msg.GetConfig(), resp.Msg.GetPending(), nil
}

func (c *MonitorClient) GetSysInfo(ctx context.Context, id string) (*monitorv1.GetSysInfoResponse, error) {
	resp, err := c.rpc.GetSysInfo(ctx, connect.NewRequest(&monitorv1.GetSysInfoRequest{Id: id}))
	if err != nil {
		return nil, wrapMon(err)
	}
	return resp.Msg, nil
}

func (c *MonitorClient) GetInventory(ctx context.Context, id string) (*monitorv1.GetInventoryResponse, error) {
	resp, err := c.rpc.GetInventory(ctx, connect.NewRequest(&monitorv1.GetInventoryRequest{Id: id}))
	if err != nil {
		return nil, wrapMon(err)
	}
	return resp.Msg, nil
}
