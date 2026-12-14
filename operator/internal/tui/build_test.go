package tui

import (
	"context"
	"errors"
	"slices"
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

func TestMintOpensBuildTab(t *testing.T) {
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
	c := plain(a)
	if len(a.buildTabs) != 1 || a.active != firstBuildTab {
		t.Fatalf("%d build tabs, active %d", len(a.buildTabs), a.active)
	}
	if !strings.Contains(c, "compiling node") || !strings.Contains(c, "linking node") || !strings.Contains(c, "succeeded") || !strings.Contains(c, "build minted-n") {
		t.Fatalf("build tab:\n%s", c)
	}
	a, cmd = send(a, press("enter"))
	if cmd == nil {
		t.Fatal("enter on a succeeded build opens nothing")
	}
	a, _ = send(a, cmd(), updateMsg{})
	if a.active != tabDashboard || a.home.selected != "minted-node-id" {
		t.Fatalf("active %d, selected %q", a.active, a.home.selected)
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
	if a.active != tabDashboard || len(a.buildTabs) != 0 {
		t.Fatalf("active %d, %d build tabs", a.active, len(a.buildTabs))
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
	if a.active != tabBuildsList || !strings.Contains(content(a), "running") {
		t.Fatalf("list:\n%s", content(a))
	}
	a, cmd = send(a, press("enter"))
	a = runAllCmds(a, cmd)
	_, b := a.buildTab("job-run-1")
	c := content(a)
	if a.active != firstBuildTab || b == nil || !b.closable() || !strings.Contains(c, "factory not configured, cannot follow the log") || !strings.Contains(c, "running") {
		t.Fatalf("running build without factory:\n%s", c)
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
	if a.active != tabDashboard || len(a.buildTabs) != 0 {
		t.Fatalf("a late mint result opened tab %d", a.active)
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
	_, b := a.buildTab("job-1")
	if b == nil || b.state != "failed" || !strings.Contains(plain(a), "✗ build minted-n") {
		t.Fatalf("build tab:\n%s", content(a))
	}
	if _, cmd = send(a, press("enter")); cmd != nil {
		t.Fatal("enter on a failed build should open nothing")
	}
	a, _ = send(a, press("esc"), updateMsg{})
	if len(a.buildTabs) != 0 || a.home.selected != before {
		t.Fatalf("%d build tabs, selected %q", len(a.buildTabs), a.home.selected)
	}
}

func TestReopenedJobIgnoresOldWatch(t *testing.T) {
	a := newBuildApp(t, &buildEnv{}, &factorytest.Fake{}, nil)
	open := openBuildMsg{jobID: "x", nodeID: "n1", state: "running"}
	a, _ = send(a, open)
	_, b := a.buildTab("x")
	old := b.gen
	a, _ = send(a, jobEventMsg{gen: old, jobID: "x", err: errors.New("reset")}, press("esc"))
	if len(a.buildTabs) != 0 {
		t.Fatal("the ended watch left the tab open")
	}
	a, _ = send(a, open)
	_, b = a.buildTab("x")
	ch := make(chan client.JobEvent)
	a, _ = send(a, watchStartedMsg{gen: b.gen, jobID: "x", events: ch, wait: func() error { return nil }, cancel: func() {}})
	a, _ = send(a, jobEventMsg{gen: old, jobID: "x"}) // the old stream ends
	_, b = a.buildTab("x")
	if !b.following || b.cancel == nil {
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
	if a.active != tabBuildsList || !strings.Contains(content(a), "failed") {
		t.Fatalf("list:\n%s", content(a))
	}
	a, cmd = send(a, press("enter"))
	a = runAllCmds(a, cmd)
	c := content(a)
	if a.active != firstBuildTab || !strings.Contains(c, "failed") || !strings.Contains(c, "compiler exploded") {
		t.Fatalf("finished build tab:\n%s", c)
	}
	if env.watch.Load() != 1 {
		t.Fatalf("WatchJob called %d times, want 1 (replay)", env.watch.Load())
	}
	a, _ = send(a, press("esc"))
	if a.active != tabBuildsList || len(a.buildTabs) != 0 {
		t.Fatalf("esc should close the tab onto the list, active %d", a.active)
	}
	a, _ = send(a, press("esc"))
	if a.active != tabBuildsList {
		t.Fatalf("esc on the list should do nothing, active %d", a.active)
	}
}

func TestHiddenBuildTabKeepsFollowing(t *testing.T) {
	a := newBuildApp(t, &buildEnv{}, &factorytest.Fake{}, nil)
	a, _ = send(a, openBuildMsg{jobID: "j1", nodeID: "n1", state: "running"})
	ch := make(chan client.JobEvent, 1)
	_, b := a.buildTab("j1")
	a, _ = send(a, watchStartedMsg{gen: b.gen, jobID: "j1", events: ch, wait: func() error { return nil }, cancel: func() {}})
	a, _ = send(a, press("tab")) // to the Dashboard (wraps)
	a, _ = send(a, jobEventMsg{gen: b.gen, jobID: "j1", ok: true, ev: client.JobEvent{Type: "log", Line: "still here"}})
	_, b = a.buildTab("j1")
	if !strings.Contains(b.view(), "still here") || a.active == firstBuildTab {
		t.Fatal("hidden tab lost the event")
	}
}

func TestRunningBuildTabRefusesClose(t *testing.T) {
	a := newBuildApp(t, &buildEnv{}, &factorytest.Fake{}, nil)
	a, _ = send(a, openBuildMsg{jobID: "j1", nodeID: "n1", state: "running"})
	for _, k := range []string{"ctrl+w", "q", "esc"} {
		a.flashText = ""
		a, _ = send(a, press(k))
		if len(a.buildTabs) != 1 || a.flashText != "build still running" {
			t.Fatalf("%s: %d build tabs, flash %q", k, len(a.buildTabs), a.flashText)
		}
	}
}

func TestBrokenWatchTabCloses(t *testing.T) {
	a := newBuildApp(t, &buildEnv{}, &factorytest.Fake{}, nil)
	a, _ = send(a, openBuildMsg{jobID: "j1", nodeID: "n1", state: "running"})
	_, b := a.buildTab("j1")
	ch := make(chan client.JobEvent)
	a, _ = send(a, watchStartedMsg{gen: b.gen, jobID: "j1", events: ch, wait: func() error { return nil }, cancel: func() {}})
	a, _ = send(a, jobEventMsg{gen: b.gen, jobID: "j1", ok: false, err: errors.New("stream reset")})
	if !strings.Contains(content(a), "stream reset") {
		t.Fatalf("no watch error:\n%s", content(a))
	}
	a, _ = send(a, press("q"))
	if len(a.buildTabs) != 0 || a.active != tabBuildsList {
		t.Fatalf("%d build tabs, active %d", len(a.buildTabs), a.active)
	}
}

func TestDuplicateJobFocusesTab(t *testing.T) {
	a := newBuildApp(t, &buildEnv{}, &factorytest.Fake{}, nil)
	open := openBuildMsg{jobID: "j1", nodeID: "n1", state: "running"}
	a, cmd := send(a, open)
	if cmd == nil {
		t.Fatal("the first open starts no watch")
	}
	a.active = tabDashboard
	a, cmd = send(a, open)
	if len(a.buildTabs) != 1 || a.active != firstBuildTab || cmd != nil {
		t.Fatalf("%d build tabs, active %d, cmd %v", len(a.buildTabs), a.active, cmd != nil)
	}
}

func TestWatchNotFoundFallsBack(t *testing.T) {
	ff := &factorytest.Fake{WatchFn: func(*factoryv1.WatchJobRequest, *connect.ServerStream[factoryv1.JobEvent]) error {
		return connect.NewError(connect.CodeNotFound, errors.New("job not found"))
	}}
	ts := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	builds := []*monitorv1.Build{{JobId: "job-gone", NodeId: "n1", State: "failed", StartedAt: ts, FinishedAt: ts, Error: "boom"}}
	a := newBuildApp(t, &buildEnv{}, ff, builds)
	a, cmd := send(a, press("b"))
	a = runAllCmds(a, cmd)
	a, cmd = send(a, press("enter"))
	a = runAllCmds(a, cmd)
	_, b := a.buildTab("job-gone")
	c := content(a)
	if b == nil || !b.closable() || !strings.Contains(c, "failed") || !strings.Contains(c, "boom") || !strings.Contains(c, "the factory no longer holds this job's log") {
		t.Fatalf("fallback:\n%s", c)
	}
}

func TestResizeReachesHiddenBuildTabs(t *testing.T) {
	a := newBuildApp(t, &buildEnv{}, &factorytest.Fake{}, nil)
	a, _ = send(a, openBuildMsg{jobID: "j1", nodeID: "n1"}, openBuildMsg{jobID: "j2", nodeID: "n1"})
	a.active = tabDashboard
	a, _ = send(a, tea.WindowSizeMsg{Width: 90, Height: 20})
	for _, b := range a.buildTabs {
		if b.width != 90 {
			t.Fatalf("tab %s width %d", b.jobID, b.width)
		}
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

func TestSucceededFollowingBuildFooterOffersOpen(t *testing.T) {
	b := &buildModel{following: true, state: "succeeded"}
	var helps []string
	for _, k := range b.footer(newKeyMap()) {
		helps = append(helps, k.Help().Desc)
	}
	if !slices.Contains(helps, "open node") || !slices.Contains(helps, "scroll") {
		t.Fatalf("footer %v", helps)
	}
}
