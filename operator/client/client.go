// Package client is the operator's thin wrapper over the factory.v1 Connect API.
// It maps Connect error codes to the sentinel errors the CLI renders.
package client

import (
	"context"
	"errors"
	"io"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/operator/internal/identity"
)

var (
	ErrNotFound           = errors.New("not found")
	ErrFactoryUnreachable = errors.New("factory unreachable")
)

type Client struct {
	rpc          factoryv1connect.FactoryServiceClient
	addr         string
	streamBuffer int
}

// New builds a client for the factory at addr over pinned mTLS with id.
// Options tune the server-stream buffer and the unary RPC timeout (WithStreamBuffer/WithTimeout); the defaults preserve prior behaviour.
func New(addr string, id identity.Identity, opts ...Option) *Client {
	o := resolveOptions(opts)
	return &Client{
		rpc:          factoryv1connect.NewFactoryServiceClient(httpClient(id, "factory", id.FactoryPub), addr, o.connectOptions()...),
		addr:         addr,
		streamBuffer: o.streamBuffer,
	}
}

func (c *Client) Addr() string { return c.addr }

// wrap maps a connect error: CodeNotFound -> ErrNotFound, CodeUnavailable or a
// transport failure (no code) -> ErrFactoryUnreachable, other codes pass through.
func wrap(err error) error {
	if err == nil {
		return nil
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		switch ce.Code() {
		case connect.CodeNotFound:
			return ErrNotFound
		case connect.CodeUnavailable:
			return ErrFactoryUnreachable
		}
		return err
	}
	return errors.Join(ErrFactoryUnreachable, err)
}

func (c *Client) ListNodes(ctx context.Context) ([]*factoryv1.ProvisioningRecord, error) {
	resp, err := c.rpc.ListNodes(ctx, connect.NewRequest(&factoryv1.ListNodesRequest{}))
	if err != nil {
		return nil, wrap(err)
	}
	return resp.Msg.GetNodes(), nil
}

func (c *Client) ListJobs(ctx context.Context) ([]*factoryv1.Job, error) {
	resp, err := c.rpc.ListJobs(ctx, connect.NewRequest(&factoryv1.ListJobsRequest{}))
	if err != nil {
		return nil, wrap(err)
	}
	return resp.Msg.GetJobs(), nil
}

func (c *Client) GetNode(ctx context.Context, id string) (*factoryv1.ProvisioningRecord, error) {
	resp, err := c.rpc.GetNode(ctx, connect.NewRequest(&factoryv1.GetNodeRequest{Id: id}))
	if err != nil {
		return nil, wrap(err)
	}
	return resp.Msg.GetNode(), nil
}

func (c *Client) MintNode(ctx context.Context, profile factoryv1.Profile, arch factoryv1.Arch, platform factoryv1.Platform) (jobID, nodeID string, err error) {
	resp, err := c.rpc.MintNode(ctx, connect.NewRequest(&factoryv1.MintNodeRequest{Profile: profile, Arch: arch, Platform: platform}))
	if err != nil {
		return "", "", wrap(err)
	}
	return resp.Msg.GetJobId(), resp.Msg.GetNodeId(), nil
}

// JobEvent is the CLI's view of one build-stream frame.
type JobEvent struct {
	Type  string // "state" | "log"
	State string
	Error string
	Line  string
}

// WatchJob streams a build job's events. It returns the event channel and a wait func
// that blocks until the stream goroutine finishes and yields its terminal error (nil on a
// clean end or ctx cancel), so a caller can tell a real stream failure from a clean close
// instead of treating every channel close the same.
func (c *Client) WatchJob(ctx context.Context, jobID string) (<-chan JobEvent, func() error, error) {
	stream, err := c.rpc.WatchJob(ctx, connect.NewRequest(&factoryv1.WatchJobRequest{JobId: jobID}))
	if err != nil {
		return nil, nil, wrap(err)
	}
	out := make(chan JobEvent, c.streamBuffer)
	var streamErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(out)
		for stream.Receive() {
			m := stream.Msg()
			ev := JobEvent{State: m.GetState(), Error: m.GetError(), Line: m.GetLine()}
			if m.GetType() == factoryv1.JobEventType_JOB_EVENT_TYPE_STATE {
				ev.Type = "state"
			} else {
				ev.Type = "log"
			}
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
		streamErr = wrap(stream.Err())
	}()
	return out, func() error { <-done; return streamErr }, nil
}

func (c *Client) DeleteNode(ctx context.Context, id string) error {
	_, err := c.rpc.DeleteNode(ctx, connect.NewRequest(&factoryv1.DeleteNodeRequest{Id: id}))
	return wrap(err)
}

func (c *Client) DownloadArtifact(ctx context.Context, id string, kind factoryv1.ArtifactKind) (io.ReadCloser, error) {
	stream, err := c.rpc.DownloadArtifact(ctx, connect.NewRequest(&factoryv1.DownloadArtifactRequest{Id: id, Kind: kind}))
	if err != nil {
		return nil, wrap(err)
	}
	return &artifactReader{stream: stream}, nil
}

type artifactReader struct {
	stream *connect.ServerStreamForClient[factoryv1.ArtifactChunk]
	buf    []byte
}

func (a *artifactReader) Read(p []byte) (int, error) {
	for len(a.buf) == 0 {
		if !a.stream.Receive() {
			if err := a.stream.Err(); err != nil {
				return 0, wrap(err) // map a mid-stream code to the CLI's sentinels
			}
			return 0, io.EOF
		}
		a.buf = a.stream.Msg().GetData()
	}
	n := copy(p, a.buf)
	a.buf = a.buf[n:]
	return n, nil
}

func (a *artifactReader) Close() error { return a.stream.Close() }
