package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fakeapate/rhiz0me/services/factory/builder"
	hubpkg "github.com/fakeapate/rhiz0me/services/factory/registry/internal/hub"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/store"
)

// fakeGen is a Generator stub for exercising the jobManager without a real build.
// It can block at the start of Generate (via release) so a test can subscribe
// while the job is mid-flight and observe the full event sequence.
type fakeGen struct {
	lines       []string
	err         error
	started     chan struct{} // closed when Generate is entered
	release     chan struct{} // Generate blocks until this is closed (nil = don't block)
	gotDebug    bool          // captures the debug flag the worker passed
	gotArch     string        // captures the arch the worker passed
	gotPlatform string        // captures the platform the worker passed
}

func (g *fakeGen) Generate(_ context.Context, outputDir, id string, debug bool, arch, platform string, logw io.Writer) (model.Node, error) {
	g.gotDebug = debug
	g.gotArch = arch
	g.gotPlatform = platform
	if g.started != nil {
		close(g.started)
	}
	if g.release != nil {
		<-g.release
	}
	for _, l := range g.lines {
		fmt.Fprintln(logw, l)
	}
	if g.err != nil {
		return model.Node{}, g.err
	}
	return model.Node{ID: id, ManifestSHA256: "deadbeef"}, nil
}

func newMemStore(t *testing.T) store.Store {
	t.Helper()
	st, err := store.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func collect(live <-chan model.JobEvent) []model.JobEvent {
	var got []model.JobEvent
	for ev := range live {
		got = append(got, ev)
	}
	return got
}

func TestJobManagerStreamsAndCommits(t *testing.T) {
	st := newMemStore(t)
	gen := &fakeGen{
		lines:   []string{"Compiling node", "Finished release"},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	m := NewJobManager(gen, st, t.TempDir(), "")

	job := m.Enqueue(false, "x86_64", "linux")
	if job.NodeID == "" || job.JobID == "" {
		t.Fatal("Enqueue must mint a job id and node id")
	}

	// Wait until the worker is inside the (blocked) build, then subscribe: state is
	// now running with no log lines yet, so the live stream carries the rest.
	<-gen.started
	replay, live, cancel := job.Subscribe()
	defer cancel()
	if len(replay) != 1 || replay[0].Type != "state" || replay[0].State != model.JobRunning {
		t.Fatalf("replay = %+v, want a single running state", replay)
	}

	close(gen.release) // let the build finish
	got := collect(live)

	want := []model.JobEvent{
		{Type: "log", Line: "Compiling node"},
		{Type: "log", Line: "Finished release"},
		{Type: "state", State: model.JobSucceeded},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("live events = %+v, want %+v", got, want)
	}

	if _, err := st.Get(context.Background(), job.NodeID); err != nil {
		t.Fatalf("successful build should record the node: %v", err)
	}
	if s := job.Snapshot(); s.State != model.JobSucceeded {
		t.Fatalf("snapshot state = %q, want succeeded", s.State)
	}
	// The arch and platform the caller enqueued must reach the generator unchanged.
	if gen.gotArch != "x86_64" || gen.gotPlatform != "linux" {
		t.Fatalf("generator saw arch=%q platform=%q, want x86_64/linux", gen.gotArch, gen.gotPlatform)
	}
}

func TestJobManagerReportsFailure(t *testing.T) {
	st := newMemStore(t)
	gen := &fakeGen{err: errors.New("cargo exploded")}
	m := NewJobManager(gen, st, t.TempDir(), "")

	job := m.Enqueue(false, "", "")
	s := waitTerminal(t, job)
	if s.State != model.JobFailed {
		t.Fatalf("state = %q, want failed", s.State)
	}
	if s.Error == "" {
		t.Fatal("failed job must carry an error message")
	}
	if _, err := st.Get(context.Background(), job.NodeID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("a failed build must not record a node")
	}
}

// TestSubscribeAfterDone confirms a late subscriber gets replay (final state + the
// whole log) and a nil live channel.
func TestSubscribeAfterDone(t *testing.T) {
	st := newMemStore(t)
	gen := &fakeGen{lines: []string{"only line"}}
	m := NewJobManager(gen, st, t.TempDir(), "")

	job := m.Enqueue(false, "", "")
	waitTerminal(t, job)

	replay, live, _ := job.Subscribe()
	if live != nil {
		t.Fatal("a finished job must yield a nil live channel")
	}
	if len(replay) != 2 || replay[0].State != model.JobSucceeded || replay[1].Line != "only line" {
		t.Fatalf("replay = %+v, want [succeeded, log]", replay)
	}
}

func TestJobManagerListNewestFirst(t *testing.T) {
	st := newMemStore(t)
	gen := &fakeGen{lines: []string{"x"}} // fast, succeeds
	m := NewJobManager(gen, st, t.TempDir(), "")

	job1 := m.Enqueue(false, "", "")
	waitTerminal(t, job1)
	job2 := m.Enqueue(false, "", "")
	waitTerminal(t, job2)

	views := m.List()
	if len(views) != 2 {
		t.Fatalf("List len = %d, want 2", len(views))
	}
	// Newest first: job2 was enqueued after job1.
	if views[0].JobID != job2.JobID || views[1].JobID != job1.JobID {
		t.Fatalf("order = [%s, %s], want job2 then job1", views[0].JobID, views[1].JobID)
	}
	if views[0].State != model.JobSucceeded {
		t.Fatalf("state = %q, want succeeded", views[0].State)
	}
	if views[0].StartedAt.IsZero() || views[0].FinishedAt.IsZero() {
		t.Fatalf("a succeeded job must carry start+finish times: %+v", views[0])
	}
	if views[0].NodeID != job2.NodeID {
		t.Fatalf("node id = %q, want %q", views[0].NodeID, job2.NodeID)
	}
}

// TestJobManagerPublishesAddedOnCommit verifies that a successful mint publishes a
// NodeAdded delta for the committed node id, the factory side of the push channel.
func TestJobManagerPublishesAddedOnCommit(t *testing.T) {
	st := newMemStore(t)
	h := hubpkg.NewNodeHub()
	sub := h.Subscribe()
	defer h.Unsubscribe(sub)
	m := NewJobManager(&fakeGen{lines: []string{"done"}}, st, t.TempDir(), "").WithNodeHub(h)

	job := m.Enqueue(false, "", "")
	waitTerminal(t, job)

	select {
	case d := <-sub:
		if d.Kind != model.NodeAdded || d.ID != job.NodeID {
			t.Fatalf("delta = %+v, want NodeAdded for %s", d, job.NodeID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no NodeAdded delta published after a successful mint")
	}
}

// TestJobManagerNoPublishOnBuildFailure verifies that a failed build commits no node
// and therefore publishes nothing.
func TestJobManagerNoPublishOnBuildFailure(t *testing.T) {
	st := newMemStore(t)
	h := hubpkg.NewNodeHub()
	sub := h.Subscribe()
	defer h.Unsubscribe(sub)
	m := NewJobManager(&fakeGen{err: errors.New("cargo exploded")}, st, t.TempDir(), "").WithNodeHub(h)

	job := m.Enqueue(false, "", "")
	waitTerminal(t, job)

	select {
	case d := <-sub:
		t.Fatalf("a failed build must not publish, got %+v", d)
	case <-time.After(100 * time.Millisecond):
	}
}

// waitTerminal polls the job snapshot until it reaches a terminal state.
func waitTerminal(t *testing.T, job *Job) model.JobSnapshot {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s := job.Snapshot(); s.State == model.JobSucceeded || s.State == model.JobFailed {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("job did not reach a terminal state in time")
	return model.JobSnapshot{}
}

// credGen writes the credential a real build leaves in keys/, so Deposit has a source.
type credGen struct{ fakeGen }

func (g *credGen) Generate(ctx context.Context, outputDir, id string, debug bool, arch, platform string, logw io.Writer) (model.Node, error) {
	src := builder.AuthPrivPath(model.NodeDir(outputDir, id))
	if err := os.MkdirAll(filepath.Dir(src), 0o700); err != nil {
		return model.Node{}, err
	}
	if err := os.WriteFile(src, []byte("cred"), 0o600); err != nil {
		return model.Node{}, err
	}
	return g.fakeGen.Generate(ctx, outputDir, id, debug, arch, platform, logw)
}

func TestJobManagerDepositsAfterCommit(t *testing.T) {
	st := newMemStore(t)
	dataRoot, vault := t.TempDir(), t.TempDir()
	m := NewJobManager(&credGen{}, st, dataRoot, vault)

	job := m.Enqueue(false, "", "")
	_, live, cancel := job.Subscribe()
	defer cancel()
	collect(live)

	if s := job.Snapshot(); s.State != model.JobSucceeded {
		t.Fatalf("state = %q (%s), want succeeded", s.State, s.Error)
	}
	if got, err := os.ReadFile(filepath.Join(vault, job.NodeID+builder.CredSuffix)); err != nil || string(got) != "cred" {
		t.Fatalf("vault credential = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(model.NodeDir(dataRoot, job.NodeID), "keys")); !os.IsNotExist(err) {
		t.Fatalf("keys folder kept after deposit (stat err %v)", err)
	}
}

// TestRunDepositFailureMarksJobFailedButKeepsRecord pins the ADR 0006 ordering: the
// credential is deposited only after the node is recorded, so a failed deposit leaves
// the Trust DB record in place and says so.
func TestRunDepositFailureMarksJobFailedButKeepsRecord(t *testing.T) {
	st := newMemStore(t)
	dataRoot, vault := t.TempDir(), t.TempDir()
	// fakeGen writes no keys/ credential, so Deposit has no source and fails.
	m := NewJobManager(&fakeGen{}, st, dataRoot, vault)

	job := m.Enqueue(false, "", "")
	s := waitTerminal(t, job)

	if s.State != model.JobFailed || !strings.Contains(s.Error, "credential was not deposited") {
		t.Fatalf("state = %q, error = %q, want failed with a not-deposited message", s.State, s.Error)
	}
	if _, err := st.Get(context.Background(), job.NodeID); err != nil {
		t.Fatalf("Trust DB record dropped after deposit failure: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vault, job.NodeID+builder.CredSuffix)); !os.IsNotExist(err) {
		t.Fatalf("vault holds a credential after a failed deposit (stat err %v)", err)
	}
}

// createFailStore rejects Create, as a Trust DB outage would.
type createFailStore struct{ store.Store }

func (createFailStore) Create(context.Context, model.Node) error { return errors.New("db down") }

// folderGen leaves the node folder a real build leaves, so cleanup has something to remove.
type folderGen struct{ fakeGen }

func (g *folderGen) Generate(ctx context.Context, outputDir, id string, debug bool, arch, platform string, logw io.Writer) (model.Node, error) {
	if err := os.MkdirAll(model.NodeDir(outputDir, id), 0o755); err != nil {
		return model.Node{}, err
	}
	return g.fakeGen.Generate(ctx, outputDir, id, debug, arch, platform, logw)
}

func TestRunCreateFailureRemovesFolderAndPublishesNothing(t *testing.T) {
	dataRoot, vault := t.TempDir(), t.TempDir()
	h := hubpkg.NewNodeHub()
	sub := h.Subscribe()
	defer h.Unsubscribe(sub)
	m := NewJobManager(&folderGen{}, createFailStore{newMemStore(t)}, dataRoot, vault).WithNodeHub(h)

	job := m.Enqueue(false, "", "")
	s := waitTerminal(t, job)

	if s.State != model.JobFailed || !strings.Contains(s.Error, "could not store node") {
		t.Fatalf("state = %q, error = %q, want failed with could not store node", s.State, s.Error)
	}
	if _, err := os.Stat(model.NodeDir(dataRoot, job.NodeID)); !os.IsNotExist(err) {
		t.Fatalf("node folder kept after Create failure (stat err %v)", err)
	}
	if ents, _ := os.ReadDir(vault); len(ents) != 0 {
		t.Fatalf("vault not empty after Create failure: %v", ents)
	}
	select {
	case d := <-sub:
		t.Fatalf("Create failure published %+v", d)
	case <-time.After(100 * time.Millisecond):
	}
}
