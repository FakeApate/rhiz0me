package regclient

// client is the monitor's one door to the registry over the seam. The roster
// syncer (List/WatchNodes) and the build mirror (ListJobs)
// (MintManifest) go through it, so the seam wire format lives in exactly one place.
// It speaks Connect; proto messages are mapped to the monitor's internal model at
// this edge.
//
// It separates two failure modes the gateway must tell apart: the Factory being
// unreachable (ErrFactoryUnreachable -> the SPA renders "factory offline") versus
// the Factory answering with an error code (passed through).

import (
	"context"
	"errors"
	"net/http"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// ErrFactoryUnreachable wraps a transport-level failure talking to the registry.
var ErrFactoryUnreachable = errors.New("factory unreachable")

type client struct {
	rpc factoryv1connect.FactoryServiceClient
}

// NewClient builds a client for the registry at base over hc (pinned mTLS in production). No client-wide timeout:
// a mint runs a full release build (minutes); callers bound each request with a
// context deadline instead.
func NewClient(base string, hc *http.Client) *client {
	// Raise the per-message read limit to 64 MiB so a MintManifest response (which carries the
	// artifact, capped at the Factory's transfer limit) is never truncated. connect-go does not
	// limit reads by default; set it explicitly as defence against a pathological response.
	return &client{rpc: factoryv1connect.NewFactoryServiceClient(hc, base,
		connect.WithReadMaxBytes(64<<20),
	)}
}

// transportErr maps a connect transport failure to ErrFactoryUnreachable, and
// passes through coded errors that represent a server-side response unchanged.
// Connect wraps connection-level failures (refused, DNS, timeout) as CodeUnavailable;
// those are indistinguishable from the factory being unreachable and are also wrapped.
func transportErr(err error) error {
	if err == nil {
		return nil
	}
	var ce *connect.Error
	if errors.As(err, &ce) && ce.Code() != connect.CodeUnavailable {
		return err // the registry answered with a meaningful code
	}
	return errors.Join(ErrFactoryUnreachable, err)
}

// List fetches the incremental record list (seam sync).
func (c *client) List(ctx context.Context, since int64) (model.RosterPage, error) {
	resp, err := c.rpc.ListNodes(ctx, connect.NewRequest(&factoryv1.ListNodesRequest{Since: since}))
	if err != nil {
		return model.RosterPage{}, transportErr(err)
	}
	out := model.RosterPage{
		ContractVersion: int(resp.Msg.GetContractVersion()),
		Cursor:          resp.Msg.GetCursor(),
		Nodes:           make([]model.NodeRecord, 0, len(resp.Msg.GetNodes())),
	}
	for _, r := range resp.Msg.GetNodes() {
		out.Nodes = append(out.Nodes, protoToRecord(r))
	}
	return out, nil
}

// WatchNodes opens the registry's live roster-event stream and returns a channel of
// mapped events plus a wait func that blocks until the stream goroutine finishes and
// yields its terminal error (nil on a clean end or ctx cancel; the Unimplemented code
// preserved so the caller can stop reconnecting against an old factory; a transport drop
// mapped to ErrFactoryUnreachable). This is the push half of the seam; the periodic
// ListNodes reconcile remains the lazy backstop, so a dropped stream is not fatal.
func (c *client) WatchNodes(ctx context.Context) (<-chan model.NodeEvent, func() error, error) {
	stream, err := c.rpc.WatchNodes(ctx, connect.NewRequest(&factoryv1.WatchNodesRequest{}))
	if err != nil {
		return nil, nil, transportErr(err)
	}
	out := make(chan model.NodeEvent, 64)
	done := make(chan struct{})
	var streamErr error
	go func() {
		defer close(out)
		defer close(done)
		for stream.Receive() {
			m := stream.Msg()
			ev := model.NodeEvent{Kind: protoToRosterKind(m.GetKind()), Record: protoToRecord(m.GetRecord())}
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
		streamErr = transportErr(stream.Err())
	}()
	return out, func() error { <-done; return streamErr }, nil
}

// ListJobs fetches the Factory's in-memory build-job summaries, newest first. The
// Factory retains terminal jobs until restart, so a periodic read is a complete
// mirror for the monitor's durable build history.
func (c *client) ListJobs(ctx context.Context) ([]model.BuildSummary, error) {
	resp, err := c.rpc.ListJobs(ctx, connect.NewRequest(&factoryv1.ListJobsRequest{}))
	if err != nil {
		return nil, transportErr(err)
	}
	out := make([]model.BuildSummary, 0, len(resp.Msg.GetJobs()))
	for _, j := range resp.Msg.GetJobs() {
		out = append(out, model.BuildSummary{
			JobID:      j.GetJobId(),
			NodeID:     j.GetNodeId(),
			State:      j.GetState(),
			StartedAt:  j.GetStartedAt(),
			FinishedAt: j.GetFinishedAt(),
			Error:      j.GetError(),
		})
	}
	return out, nil
}

// listTimeout bounds a single sync fetch so a hung registry cannot stall the loop.
const listTimeout = 30 * time.Second
