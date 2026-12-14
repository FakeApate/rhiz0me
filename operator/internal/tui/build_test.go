package tui

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/console"
	"github.com/fakeapate/rhiz0me/operator/internal/factorytest"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

// buildEnv records what the fake Factory saw. The roster already holds the node the
// mint returns, with reachability unknown.
type buildEnv struct {
	got       atomic.Pointer[factoryv1.MintNodeRequest]
	watch     atomic.Int32
	noFactory atomic.Bool
}

func newBuildApp(t *testing.T, env *buildEnv, ff *factorytest.Fake, builds []*monitorv1.Build) app {
	t.Helper()
	mon := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			n := protoNode("minted-node-id")
			n.Reachability = monitorv1.Reachability_REACHABILITY_UNKNOWN
			ns := []*monitorv1.Node{protoNode("n1"), n}
			return &monitorv1.ListNodesResponse{Nodes: ns}, nil
		},
		BuildsFn: func(*monitorv1.ListBuildsRequest) (*monitorv1.ListBuildsResponse, error) {
			return &monitorv1.ListBuildsResponse{Builds: builds}, nil
		},
		SyncFn: func(*monitorv1.GetSyncStatusRequest) (*monitorv1.GetSyncStatusResponse, error) {
			return &monitorv1.GetSyncStatusResponse{FactoryConfigured: !env.noFactory.Load()}, nil
		},
		WatchTelemetryFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
			_ = s.Send(&monitorv1.WatchTelemetryResponse{})
			<-ctx.Done()
			return ctx.Err()
		},
	})
	m := client.NewMonitor(mon, mtlstest.ID)
	core := console.New(m)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go core.Run(ctx)
	waitFor(t, func() bool {
		s := core.Snapshot()
		return s.Connected && s.FactoryConfigured == !env.noFactory.Load() && len(s.Nodes) == 2
	})
	d := Deps{Core: core, Monitor: m, Factory: client.New(factorytest.Start(t, ff), mtlstest.ID)}
	a, _ := send(newApp(d), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{}, press("esc"))
	return a
}

func TestMintFlow(t *testing.T) {
	env := &buildEnv{}
	ff := &factorytest.Fake{
		MintFn: func(r *factoryv1.MintNodeRequest) (*factoryv1.MintNodeResponse, error) {
			env.got.Store(r)
			return &factoryv1.MintNodeResponse{JobId: "job-1", NodeId: "minted-node-id"}, nil
		},
		WatchFn: func(_ *factoryv1.WatchJobRequest, s *connect.ServerStream[factoryv1.JobEvent]) error {
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_STATE, State: "running"})
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_LOG, Line: "compiling node"})
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_LOG, Line: "linking node"})
			return s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_STATE, State: "succeeded"})
		},
	}
	a := newBuildApp(t, env, ff, nil)
	a, _ = send(a, press("m"))
	if a.overlay == nil {
		t.Fatal("mint dialog not open")
	}
	a, _ = send(a, press("l"), press("tab"), press("l")) // debug, armv6l
	a, cmd := send(a, press("enter"))
	a = runAllCmds(a, cmd)
	r := env.got.Load()
	if r.GetProfile() != factoryv1.Profile_PROFILE_DEBUG || r.GetArch() != factoryv1.Arch_ARCH_ARMV6L || r.GetPlatform() != factoryv1.Platform_PLATFORM_LINUX {
		t.Fatalf("mint request: %v", r)
	}
	c := content(a)
	if a.screen != screenBuild || !strings.Contains(c, "compiling node") || !strings.Contains(c, "linking node") || !strings.Contains(c, "succeeded") {
		t.Fatalf("build page:\n%s", c)
	}
	a, cmd = send(a, updateMsg{}, press("esc"))
	a, _ = send(a, cmd())
	if a.screen != screenHome || a.home.selected != "minted-node-id" {
		t.Fatalf("screen %v, selected %q", a.screen, a.home.selected)
	}
	if !strings.Contains(content(a), "waiting for first probe") {
		t.Fatalf("no probe hint:\n%s", content(a))
	}
}

func TestMintFactoryDown(t *testing.T) {
	ff := &factorytest.Fake{MintFn: func(*factoryv1.MintNodeRequest) (*factoryv1.MintNodeResponse, error) {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("factory unreachable"))
	}}
	a := newBuildApp(t, &buildEnv{}, ff, nil)
	a, _ = send(a, press("m"))
	a, cmd := send(a, press("enter"))
	a = runAllCmds(a, cmd)
	if a.overlay == nil || !strings.Contains(content(a), "unreachable") {
		t.Fatalf("dialog should stay open with the error:\n%s", content(a))
	}
	if a.screen != screenHome {
		t.Fatalf("screen %v", a.screen)
	}
}

func TestMintNotConfigured(t *testing.T) {
	env := &buildEnv{}
	env.noFactory.Store(true)
	ts := time.Now().UTC().Format(time.RFC3339)
	builds := []*monitorv1.Build{{JobId: "job-run-1", NodeId: "n1", State: "running", StartedAt: ts}}
	a := newBuildApp(t, env, &factorytest.Fake{}, builds)
	a.deps.Factory = nil
	a, _ = send(a, press("m"))
	if a.overlay != nil || !strings.Contains(a.flashText, "not configured") {
		t.Fatalf("overlay %v, flash %q", a.overlay, a.flashText)
	}
	a, cmd := send(a, press("b")) // the list is a Monitor call
	a = runAllCmds(a, cmd)
	if a.screen != screenBuilds || !strings.Contains(content(a), "running") {
		t.Fatalf("list:\n%s", content(a))
	}
	a, cmd = send(a, press("enter"))
	a = runAllCmds(a, cmd)
	if a.screen != screenBuild || a.build.following || !strings.Contains(content(a), "factory not configured") {
		t.Fatalf("running build without factory:\n%s", content(a))
	}
}

func TestMintEscWhileBusy(t *testing.T) {
	a := newBuildApp(t, &buildEnv{}, &factorytest.Fake{}, nil)
	a, _ = send(a, press("m"), press("enter")) // the mint command is not run
	a, cmd := send(a, press("esc"))
	a, _ = send(a, cmd())
	if a.overlay != nil {
		t.Fatal("esc should close the busy dialog")
	}
	a, _ = send(a, mintDoneMsg{jobID: "late", nodeID: "late-node"})
	if a.screen != screenHome {
		t.Fatalf("a late mint result opened screen %v", a.screen)
	}
}

func TestFailedBuildDoesNotSelect(t *testing.T) {
	ff := &factorytest.Fake{
		MintFn: func(*factoryv1.MintNodeRequest) (*factoryv1.MintNodeResponse, error) {
			return &factoryv1.MintNodeResponse{JobId: "job-1", NodeId: "minted-node-id"}, nil
		},
		WatchFn: func(_ *factoryv1.WatchJobRequest, s *connect.ServerStream[factoryv1.JobEvent]) error {
			return s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_STATE, State: "failed", Error: "boom"})
		},
	}
	a := newBuildApp(t, &buildEnv{}, ff, nil)
	a.home.selectNode("n1")
	before := a.home.selected
	a, _ = send(a, press("m"))
	a, cmd := send(a, press("enter"))
	a = runAllCmds(a, cmd)
	if a.build.state != "failed" {
		t.Fatalf("state %q", a.build.state)
	}
	a, cmd = send(a, press("esc"))
	a, _ = send(a, cmd())
	if a.home.selected != before || a.pendingNode != "" {
		t.Fatalf("failed build selected %q (pending %q)", a.home.selected, a.pendingNode)
	}
}

func TestReopenedJobIgnoresOldWatch(t *testing.T) {
	a := newBuildApp(t, &buildEnv{}, &factorytest.Fake{}, nil)
	open := openBuildMsg{jobID: "x", nodeID: "n1", state: "running", from: screenBuilds}
	a, _ = send(a, open)
	old := a.build.gen
	a, cmd := send(a, press("esc"))
	a, _ = send(a, cmd(), open)
	ch := make(chan client.JobEvent)
	a, _ = send(a, watchStartedMsg{gen: a.build.gen, jobID: "x", events: ch, wait: func() error { return nil }, cancel: func() {}})
	a, _ = send(a, jobEventMsg{gen: old, jobID: "x"}) // the old stream ends
	if !a.build.following || a.build.cancel == nil {
		t.Fatal("the old watch's end stopped the new one")
	}
}

func TestBuildList(t *testing.T) {
	env := &buildEnv{}
	ff := &factorytest.Fake{WatchFn: func(*factoryv1.WatchJobRequest, *connect.ServerStream[factoryv1.JobEvent]) error {
		env.watch.Add(1)
		return nil
	}}
	ts := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	builds := []*monitorv1.Build{{JobId: "job-aaaa-1", NodeId: "n1", State: "failed", StartedAt: ts, FinishedAt: ts, Error: "compiler exploded"}}
	a := newBuildApp(t, env, ff, builds)
	a, cmd := send(a, press("b"))
	a = runAllCmds(a, cmd)
	if a.screen != screenBuilds || !strings.Contains(content(a), "failed") {
		t.Fatalf("list:\n%s", content(a))
	}
	a, cmd = send(a, press("enter"))
	a = runAllCmds(a, cmd)
	c := content(a)
	if a.screen != screenBuild || !strings.Contains(c, "failed") || !strings.Contains(c, "compiler exploded") {
		t.Fatalf("finished build page:\n%s", c)
	}
	if env.watch.Load() != 0 {
		t.Fatal("WatchJob called for a finished build")
	}
	a, cmd = send(a, press("esc"))
	a, _ = send(a, cmd())
	if a.screen != screenBuilds {
		t.Fatalf("esc should return to the list, got %v", a.screen)
	}
	a, cmd = send(a, press("esc"))
	a, _ = send(a, cmd())
	if a.screen != screenHome {
		t.Fatalf("esc should return home, got %v", a.screen)
	}
}

// The Monitor's sync flag can lag or fail; mint depends on the Factory client alone.
func TestMintIgnoresSyncFlag(t *testing.T) {
	env := &buildEnv{}
	env.noFactory.Store(true)
	a := newBuildApp(t, env, &factorytest.Fake{}, nil)
	a, _ = send(a, press("m"))
	if a.overlay == nil {
		t.Fatalf("mint refused: %q", a.flashText)
	}
}
