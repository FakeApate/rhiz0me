package mirror

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

type fakeClient struct {
	mu    sync.Mutex
	jobs  []model.BuildSummary
	err   error
	calls int
}

func (f *fakeClient) ListJobs(context.Context) ([]model.BuildSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.jobs, nil
}

type fakeStore struct {
	mu    sync.Mutex
	got   []model.BuildSummary
	fail  string
	calls int
}

func (f *fakeStore) UpsertBuild(_ context.Context, b model.BuildSummary) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if b.JobID == f.fail {
		return errors.New("boom")
	}
	f.got = append(f.got, b)
	return nil
}

func testJobs() []model.BuildSummary {
	return []model.BuildSummary{
		{JobID: "j2", NodeID: "n2", State: "succeeded", StartedAt: "t2", FinishedAt: "t3"},
		{JobID: "j1", NodeID: "n1", State: "failed", StartedAt: "t1", FinishedAt: "t2", Error: "compile"},
	}
}

func TestSyncOnceMirrorsEveryJob(t *testing.T) {
	cl := &fakeClient{jobs: testJobs()}
	st := &fakeStore{}
	var logs []string
	s := New(cl, st, time.Second, func(f string, a ...any) {
		logs = append(logs, fmt.Sprintf(f, a...))
	})

	s.syncOnce(context.Background())

	if len(st.got) != 2 || st.got[0].JobID != "j2" || st.got[1].JobID != "j1" {
		t.Fatalf("mirrored = %+v", st.got)
	}
	if st.got[1].Error != "compile" || st.got[0].FinishedAt != "t3" {
		t.Fatalf("fields not preserved: %+v", st.got)
	}
	if len(logs) != 0 {
		t.Fatalf("unexpected logs: %v", logs)
	}
}

func TestSyncOnceListErrorIsLoggedAndRetried(t *testing.T) {
	cl := &fakeClient{err: errors.New("factory down")}
	st := &fakeStore{}
	var logs []string
	s := New(cl, st, time.Second, func(f string, a ...any) {
		logs = append(logs, fmt.Sprintf(f, a...))
	})

	s.syncOnce(context.Background())
	if len(st.got) != 0 {
		t.Fatalf("store wrote on list error: %+v", st.got)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "list jobs") {
		t.Fatalf("logs = %v, want one list error", logs)
	}
}

func TestSyncOnceStoreErrorDoesNotStopTheBatch(t *testing.T) {
	jobs := []model.BuildSummary{
		{JobID: "j1", NodeID: "n1", State: "queued"},
		{JobID: "j2", NodeID: "n2", State: "running"},
		{JobID: "j3", NodeID: "n3", State: "succeeded"},
	}
	cl := &fakeClient{jobs: jobs}
	st := &fakeStore{fail: "j2"}
	var logs []string
	s := New(cl, st, time.Second, func(f string, a ...any) {
		logs = append(logs, fmt.Sprintf(f, a...))
	})

	s.syncOnce(context.Background())

	if st.calls != 3 {
		t.Fatalf("store calls = %d, want 3", st.calls)
	}
	if len(st.got) != 2 || st.got[0].JobID != "j1" || st.got[1].JobID != "j3" {
		t.Fatalf("mirrored = %+v, want j1 and j3", st.got)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "j2") {
		t.Fatalf("logs = %v, want one j2 error", logs)
	}
}

func TestRunStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := New(&fakeClient{jobs: testJobs()}, &fakeStore{}, 5*time.Millisecond, func(string, ...any) {})

	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop on a cancelled context")
	}
}

// deadlineClient records whether ListJobs was called with a deadline.
type deadlineClient struct{ hadDeadline bool }

func (d *deadlineClient) ListJobs(ctx context.Context) ([]model.BuildSummary, error) {
	_, d.hadDeadline = ctx.Deadline()
	return nil, nil
}

func TestSyncOnceBoundsTheFetch(t *testing.T) {
	cl := &deadlineClient{}
	New(cl, &fakeStore{}, time.Minute, func(string, ...any) {}).syncOnce(context.Background())
	if !cl.hadDeadline {
		t.Fatal("ListJobs called without a deadline: a hung Factory would stall the mirror")
	}
}
