package regclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
)

type fakeFactory struct {
	factoryv1connect.UnimplementedFactoryServiceHandler
	listJobs func(*factoryv1.ListJobsRequest) (*factoryv1.ListJobsResponse, error)
}

func (f fakeFactory) ListJobs(_ context.Context, r *connect.Request[factoryv1.ListJobsRequest]) (*connect.Response[factoryv1.ListJobsResponse], error) {
	resp, err := f.listJobs(r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

func startFake(t *testing.T, f fakeFactory) *client {
	t.Helper()
	mux := http.NewServeMux()
	path, h := factoryv1connect.NewFactoryServiceHandler(f)
	mux.Handle(path, h)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return NewClient(ts.URL, http.DefaultClient)
}

func TestRegistryClientListJobs(t *testing.T) {
	c := startFake(t, fakeFactory{listJobs: func(*factoryv1.ListJobsRequest) (*factoryv1.ListJobsResponse, error) {
		return &factoryv1.ListJobsResponse{Jobs: []*factoryv1.Job{
			{JobId: "j2", NodeId: "n2", State: "succeeded", StartedAt: "t2", FinishedAt: "t3"},
			{JobId: "j1", NodeId: "n1", State: "failed", StartedAt: "t1", FinishedAt: "t2", Error: "boom"},
		}}, nil
	}})

	jobs, err := c.ListJobs(context.Background())
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	if len(jobs) != 2 || jobs[0].JobID != "j2" || jobs[1].Error != "boom" {
		t.Fatalf("jobs = %+v", jobs)
	}
}
