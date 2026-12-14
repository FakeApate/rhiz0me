package server

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/build"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	istore "github.com/fakeapate/rhiz0me/services/factory/registry/internal/store"
)

// newMemStore opens an in-memory SQLite store for a test.
func newMemStore(t *testing.T) istore.Store {
	t.Helper()
	store, err := istore.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// fakeGen is a Generator stub for exercising the Jobs manager without a real build.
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

// waitTerminal polls the job snapshot until it reaches a terminal state.
func waitTerminal(t *testing.T, job *build.Job) model.JobSnapshot {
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
