package client

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/operator/internal/factorytest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

func TestGetNodeNotFound(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		GetFn: func(*factoryv1.GetNodeRequest) (*factoryv1.GetNodeResponse, error) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("nope"))
		},
	})
	_, err := New(addr, mtlstest.ID).GetNode(context.Background(), "x")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestDownloadReassembles(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		DownloadFn: func(_ *factoryv1.DownloadArtifactRequest, s *connect.ServerStream[factoryv1.ArtifactChunk]) error {
			_ = s.Send(&factoryv1.ArtifactChunk{Data: []byte("hello ")})
			_ = s.Send(&factoryv1.ArtifactChunk{Data: []byte("world")})
			return nil
		},
	})
	rc, err := New(addr, mtlstest.ID).DownloadArtifact(context.Background(), "id", factoryv1.ArtifactKind_ARTIFACT_KIND_BINARY)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "hello world" {
		t.Fatalf("got %q", got)
	}
}

func TestUnreachable(t *testing.T) {
	// Nothing listening on this addr -> transport failure -> ErrFactoryUnreachable.
	_, err := New("https://127.0.0.1:1", mtlstest.ID).ListNodes(context.Background())
	if !errors.Is(err, ErrFactoryUnreachable) {
		t.Fatalf("err = %v, want ErrFactoryUnreachable", err)
	}
}

func TestListJobs(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		ListJobsFn: func(*factoryv1.ListJobsRequest) (*factoryv1.ListJobsResponse, error) {
			return &factoryv1.ListJobsResponse{Jobs: []*factoryv1.Job{
				{JobId: "j2", NodeId: "n2", State: "running"},
				{JobId: "j1", NodeId: "n1", State: "succeeded", FinishedAt: "2026-06-12T00:00:00Z"},
			}}, nil
		},
	})
	jobs, err := New(addr, mtlstest.ID).ListJobs(context.Background())
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	if len(jobs) != 2 || jobs[0].GetJobId() != "j2" || jobs[1].GetState() != "succeeded" {
		t.Fatalf("jobs = %+v, want [j2 running, j1 succeeded]", jobs)
	}
}

func TestListJobsUnreachable(t *testing.T) {
	_, err := New("https://127.0.0.1:1", mtlstest.ID).ListJobs(context.Background())
	if !errors.Is(err, ErrFactoryUnreachable) {
		t.Fatalf("err = %v, want ErrFactoryUnreachable", err)
	}
}

func TestMintNodeReturnsIDsAndSendsRequest(t *testing.T) {
	var got *factoryv1.MintNodeRequest
	addr := factorytest.Start(t, &factorytest.Fake{
		MintFn: func(r *factoryv1.MintNodeRequest) (*factoryv1.MintNodeResponse, error) {
			got = r
			return &factoryv1.MintNodeResponse{JobId: "j1", NodeId: "n1"}, nil
		},
	})
	job, node, err := New(addr, mtlstest.ID).MintNode(context.Background(),
		factoryv1.Profile_PROFILE_UNSPECIFIED, factoryv1.Arch_ARCH_UNSPECIFIED, factoryv1.Platform_PLATFORM_UNSPECIFIED)
	if err != nil || job != "j1" || node != "n1" {
		t.Fatalf("job=%q node=%q err=%v", job, node, err)
	}
	if got == nil {
		t.Fatal("server never saw the request")
	}
}

func TestMintNodeUnreachable(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		MintFn: func(*factoryv1.MintNodeRequest) (*factoryv1.MintNodeResponse, error) {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("down"))
		},
	})
	_, _, err := New(addr, mtlstest.ID).MintNode(context.Background(), 0, 0, 0)
	if !errors.Is(err, ErrFactoryUnreachable) {
		t.Fatalf("err = %v, want ErrFactoryUnreachable", err)
	}
}

func TestDeleteNodeSurfacesNotFound(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		DeleteFn: func(*factoryv1.DeleteNodeRequest) (*factoryv1.DeleteNodeResponse, error) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("gone"))
		},
	})
	if err := New(addr, mtlstest.ID).DeleteNode(context.Background(), "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestDeleteNodeOK(t *testing.T) {
	var id string
	addr := factorytest.Start(t, &factorytest.Fake{
		DeleteFn: func(r *factoryv1.DeleteNodeRequest) (*factoryv1.DeleteNodeResponse, error) {
			id = r.GetId()
			return &factoryv1.DeleteNodeResponse{}, nil
		},
	})
	if err := New(addr, mtlstest.ID).DeleteNode(context.Background(), "n9"); err != nil || id != "n9" {
		t.Fatalf("err=%v id=%q", err, id)
	}
}

func TestWatchJobMapsFramesAndClosesOnCleanEnd(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		WatchFn: func(_ *factoryv1.WatchJobRequest, s *connect.ServerStream[factoryv1.JobEvent]) error {
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_STATE, State: "building"})
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_LOG, Line: "hi"})
			return nil
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch, wait, err := New(addr, mtlstest.ID).WatchJob(ctx, "j")
	if err != nil {
		t.Fatal(err)
	}
	var got []JobEvent
	for ev := range ch {
		got = append(got, ev)
	}
	if len(got) != 2 || got[0] != (JobEvent{Type: "state", State: "building"}) || got[1] != (JobEvent{Type: "log", Line: "hi"}) {
		t.Fatalf("events = %+v", got)
	}
	if err := wait(); err != nil {
		t.Fatalf("wait = %v, want nil on clean end", err)
	}
}

// A server that never ends the stream: cancelling ctx must close the channel and release
// the stream goroutine (wait returns).
func TestWatchJobCtxCancelClosesChannel(t *testing.T) {
	release := make(chan struct{})
	addr := factorytest.Start(t, &factorytest.Fake{
		WatchFn: func(_ *factoryv1.WatchJobRequest, s *connect.ServerStream[factoryv1.JobEvent]) error {
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_LOG, Line: "first"})
			<-release
			return nil
		},
	})
	t.Cleanup(func() { close(release) }) // LIFO: runs before the server's Close
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, wait, err := New(addr, mtlstest.ID).WatchJob(ctx, "j")
	if err != nil {
		t.Fatal(err)
	}
	if ev := <-ch; ev.Line != "first" {
		t.Fatalf("first event = %+v", ev)
	}
	cancel()
	closed := make(chan struct{})
	go func() {
		for range ch {
		}
		_ = wait()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("channel not closed and goroutine not released after ctx cancel")
	}
}
