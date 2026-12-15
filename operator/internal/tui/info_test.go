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

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/console"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

// runAll runs cmd through runAllCmds and fails when a fetch is still in flight, so a
// slow machine fails loudly instead of dropping the fetch.
func runAll(t *testing.T, a app, cmd tea.Cmd) app {
	t.Helper()
	a = runAllCmds(a, cmd)
	if len(a.fetching) > 0 {
		t.Fatalf("fetch still in flight: %v", a.fetching)
	}
	return a
}

// runAllCmds executes cmd, including the commands of a batch, and feeds every message back
// to the app. Commands that block over 300 ms (timers, spinner ticks) are skipped.
func runAllCmds(a app, cmd tea.Cmd) app {
	if cmd == nil {
		return a
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				a = runAllCmds(a, c)
			}
			return a
		}
		if _, ok := msg.(tea.QuitMsg); ok || msg == nil {
			return a
		}
		a, next := send(a, msg)
		return runAllCmds(a, next)
	case <-time.After(300 * time.Millisecond):
		return a
	}
}

type infoEnv struct {
	calls   atomic.Int32
	sysErr  atomic.Bool
	sysinfo *monitorv1.SysInfo // the probe values the roster and node fetch report
	live    *monitorv1.SysInfo // what GetSysInfo reports
}

func newInfoApp(t *testing.T, env *infoEnv, events []*monitorv1.Event, ids ...string) (app, *console.Core) {
	t.Helper()
	node := func(id string) *monitorv1.Node {
		n := protoNode(id)
		n.Sysinfo = env.sysinfo
		n.RttMs = 42
		n.LastChecked = time.Now().Add(-30 * time.Second).UTC().Format(time.RFC3339)
		return n
	}
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			var ns []*monitorv1.Node
			for _, id := range ids {
				ns = append(ns, node(id))
			}
			return &monitorv1.ListNodesResponse{Nodes: ns}, nil
		},
		GetFn: func(r *monitorv1.GetNodeRequest) (*monitorv1.GetNodeResponse, error) {
			return &monitorv1.GetNodeResponse{Node: node(r.GetId())}, nil
		},
		SysInfoFn: func(*monitorv1.GetSysInfoRequest) (*monitorv1.GetSysInfoResponse, error) {
			env.calls.Add(1)
			if env.sysErr.Load() {
				return nil, connect.NewError(connect.CodeUnavailable, errors.New("node unreachable"))
			}
			return &monitorv1.GetSysInfoResponse{Sysinfo: env.live, Host: map[string]string{"/etc/a": "alpha contents"}}, nil
		},
		EventsFn: func(r *monitorv1.ListEventsRequest) (*monitorv1.ListEventsResponse, error) {
			var out []*monitorv1.Event
			for _, e := range events {
				if e.GetId() > r.GetSince() {
					out = append(out, e)
				}
			}
			return &monitorv1.ListEventsResponse{Events: out}, nil
		},
		WatchTelemetryFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
			_ = s.Send(&monitorv1.WatchTelemetryResponse{})
			<-ctx.Done()
			return ctx.Err()
		},
	})
	core := console.New(client.NewMonitor(addr, mtlstest.ID))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go core.Run(ctx)
	waitFor(t, func() bool {
		s := core.Snapshot()
		return s.Connected && len(s.Nodes) == len(ids) && len(s.Events) == len(events)
	})
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{}, press("enter"))
	return a, core
}

func TestInventoryFetchesOnFirstOpen(t *testing.T) {
	env := &infoEnv{}
	a, _ := newInfoApp(t, env, nil, "n1")
	a, cmd := send(a, press("2"))
	a = runAll(t, a, cmd)
	if env.calls.Load() != 1 {
		t.Fatalf("calls after first open: %d", env.calls.Load())
	}
	a, cmd = send(a, press("1"))
	a = runAll(t, a, cmd)
	a, cmd = send(a, press("2"))
	a = runAll(t, a, cmd)
	if env.calls.Load() != 1 {
		t.Fatalf("calls after reopen: %d", env.calls.Load())
	}
}

func TestInventoryContentsStates(t *testing.T) {
	env := &infoEnv{}
	a, _ := newInfoApp(t, env, nil, "n1")
	env.sysErr.Store(true) // the first fetch fails, so the core has an error and no files
	a, cmd := send(a, press("2"))
	a = runAll(t, a, cmd)
	a, _ = send(a, press("enter"))
	if a.home.detail.paneOpen {
		t.Fatal("pane opened without a row")
	}
	// An inventory row to open: stage one so the table has a row.
	a = typeAdd(a, "/etc/a")
	a, _ = send(a, press("enter"))
	if c := content(a); !strings.Contains(c, "fetch failed") || !strings.Contains(c, "no contents yet") {
		t.Fatalf("failed first fetch:\n%s", c)
	}

	env.sysErr.Store(false)
	a, cmd = send(a, press("r"))
	a = runAll(t, a, cmd)
	if c := content(a); !strings.Contains(c, "alpha contents") || !strings.Contains(c, "fetched ") {
		t.Fatalf("after fetch:\n%s", c)
	}
	env.sysErr.Store(true)
	a, cmd = send(a, press("r"))
	a = runAll(t, a, cmd)
	c := content(a)
	if !strings.Contains(c, "fetch failed") || !strings.Contains(c, "older contents, fetched") || !strings.Contains(c, "alpha contents") {
		t.Fatalf("failed refetch:\n%s", c)
	}
}

func TestInventoryNotFetchedYet(t *testing.T) {
	d := detailModel{}
	if got := d.inventoryText("/etc/a", time.Now()); !strings.Contains(got, "not fetched yet, r to fetch") {
		t.Fatalf("got %q", got)
	}
}

// typeAdd opens the inventory add form and types path into it.
func typeAdd(a app, path string) app {
	a, cmd := send(a, press("a"))
	a = run(a, cmd)
	a = typeText(a, path)
	a, cmd = send(a, press("enter"))
	return run(a, cmd)
}

func TestSysinfoRefresh(t *testing.T) {
	env := &infoEnv{
		sysinfo: &monitorv1.SysInfo{UptimeS: 60, Load1: 9, User: "probe"},
		live:    &monitorv1.SysInfo{UptimeS: 7200, Load1: 0.5, Load5: 1.25, Load15: 2, MemUsedPct: 61, User: "rhiz0me"},
	}
	a, _ := newInfoApp(t, env, nil, "n1")
	a, _ = send(a, press("3"))
	if !strings.Contains(content(a), "probe") {
		t.Fatalf("probe values missing:\n%s", content(a))
	}
	a, cmd := send(a, press("r"))
	a, cmd = send(a, cmd())
	if !a.home.detail.refreshing || !strings.Contains(content(a), "fetching") {
		t.Fatalf("no spinner while fetching:\n%s", content(a))
	}
	if cmd == nil {
		t.Fatal("no spinner tick on refresh start")
	}
	a = runAll(t, a, cmd)
	if env.calls.Load() != 1 {
		t.Fatalf("calls: %d", env.calls.Load())
	}
	c := content(a)
	for _, want := range []string{"2h0m0s", "0.50 1.25 2.00", "61% used", "rhiz0me"} {
		if !strings.Contains(c, want) {
			t.Fatalf("missing %q:\n%s", want, c)
		}
	}
	if a.home.detail.refreshing {
		t.Fatal("still refreshing")
	}
}

func TestHealthShowsLatestProbe(t *testing.T) {
	a, _ := newInfoApp(t, &infoEnv{}, nil, "n1")
	a, _ = send(a, press("4"))
	c := content(a)
	for _, want := range []string{"reachability  reachable", "42 ms", "30s ago"} {
		if !strings.Contains(c, want) {
			t.Fatalf("missing %q:\n%s", want, c)
		}
	}
}

func TestInventoryShowsFetchingWhileInFlight(t *testing.T) {
	a, _ := newInfoApp(t, &infoEnv{}, nil, "n1")
	a, cmd := send(a, press("2"))
	if !a.home.detail.refreshing {
		t.Fatal("not refreshing after opening Inventory")
	}
	if got := a.home.detail.inventoryText("/etc/a", time.Now()); !strings.Contains(got, "fetching…") {
		t.Fatalf("got %q", got)
	}
	runAll(t, a, cmd)
}
