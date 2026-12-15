// Package factorytest provides a programmable in-process factory.v1 Connect server
// for operator tests. Unset funcs return CodeUnimplemented.
package factorytest

import (
	"context"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

type Fake struct {
	factoryv1connect.UnimplementedFactoryServiceHandler
	ListFn     func(*factoryv1.ListNodesRequest) (*factoryv1.ListNodesResponse, error)
	GetFn      func(*factoryv1.GetNodeRequest) (*factoryv1.GetNodeResponse, error)
	MintFn     func(*factoryv1.MintNodeRequest) (*factoryv1.MintNodeResponse, error)
	WatchFn    func(*factoryv1.WatchJobRequest, *connect.ServerStream[factoryv1.JobEvent]) error
	DeleteFn   func(*factoryv1.DeleteNodeRequest) (*factoryv1.DeleteNodeResponse, error)
	DownloadFn func(*factoryv1.DownloadArtifactRequest, *connect.ServerStream[factoryv1.ArtifactChunk]) error
	ListJobsFn func(*factoryv1.ListJobsRequest) (*factoryv1.ListJobsResponse, error)
}

func (f *Fake) ListNodes(ctx context.Context, r *connect.Request[factoryv1.ListNodesRequest]) (*connect.Response[factoryv1.ListNodesResponse], error) {
	if f.ListFn == nil {
		return f.UnimplementedFactoryServiceHandler.ListNodes(ctx, r)
	}
	m, err := f.ListFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}

func (f *Fake) GetNode(ctx context.Context, r *connect.Request[factoryv1.GetNodeRequest]) (*connect.Response[factoryv1.GetNodeResponse], error) {
	if f.GetFn == nil {
		return f.UnimplementedFactoryServiceHandler.GetNode(ctx, r)
	}
	m, err := f.GetFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}

func (f *Fake) MintNode(ctx context.Context, r *connect.Request[factoryv1.MintNodeRequest]) (*connect.Response[factoryv1.MintNodeResponse], error) {
	if f.MintFn == nil {
		return f.UnimplementedFactoryServiceHandler.MintNode(ctx, r)
	}
	m, err := f.MintFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}

func (f *Fake) WatchJob(ctx context.Context, r *connect.Request[factoryv1.WatchJobRequest], s *connect.ServerStream[factoryv1.JobEvent]) error {
	if f.WatchFn == nil {
		return f.UnimplementedFactoryServiceHandler.WatchJob(ctx, r, s)
	}
	return f.WatchFn(r.Msg, s)
}

func (f *Fake) DeleteNode(ctx context.Context, r *connect.Request[factoryv1.DeleteNodeRequest]) (*connect.Response[factoryv1.DeleteNodeResponse], error) {
	if f.DeleteFn == nil {
		return f.UnimplementedFactoryServiceHandler.DeleteNode(ctx, r)
	}
	m, err := f.DeleteFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}

func (f *Fake) DownloadArtifact(ctx context.Context, r *connect.Request[factoryv1.DownloadArtifactRequest], s *connect.ServerStream[factoryv1.ArtifactChunk]) error {
	if f.DownloadFn == nil {
		return f.UnimplementedFactoryServiceHandler.DownloadArtifact(ctx, r, s)
	}
	return f.DownloadFn(r.Msg, s)
}

func (f *Fake) ListJobs(ctx context.Context, r *connect.Request[factoryv1.ListJobsRequest]) (*connect.Response[factoryv1.ListJobsResponse], error) {
	if f.ListJobsFn == nil {
		return f.UnimplementedFactoryServiceHandler.ListJobs(ctx, r)
	}
	m, err := f.ListJobsFn(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(m), nil
}

// Start mounts f on a pinned-mTLS test server (see mtlstest.ID) and returns its https base URL.
func Start(t *testing.T, f *Fake) string {
	t.Helper()
	mux := http.NewServeMux()
	path, h := factoryv1connect.NewFactoryServiceHandler(f)
	mux.Handle(path, h)
	return mtlstest.Start(t, mux)
}
