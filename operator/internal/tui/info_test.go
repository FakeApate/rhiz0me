package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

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
		sysinfo: &monitorv1.SysInfo{UptimeS: proto.Int64(60), Load1: proto.Float64(9), User: "probe"},
		live:    &monitorv1.SysInfo{UptimeS: proto.Int64(7200), Load1: proto.Float64(0.5), Load5: proto.Float64(1.25), Load15: proto.Float64(2), MemTotalBytes: proto.Uint64(100), MemUsedBytes: proto.Uint64(61), User: "rhiz0me"},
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
	for _, want := range []string{"2h 0m", "0.50 1.25 2.00", "(61%)", "rhiz0me"} {
		if !strings.Contains(c, want) {
			t.Fatalf("missing %q:\n%s", want, c)
		}
	}
	if a.home.detail.refreshing {
		t.Fatal("still refreshing")
	}
}

func TestSysinfoScrolls(t *testing.T) {
	si := &monitorv1.SysInfo{User: "node"}
	for i := range 60 {
		si.Temperatures = append(si.Temperatures, &monitorv1.Temperature{Label: fmt.Sprintf("sensor-%02d", i), Celsius: 40})
	}
	a, _ := newInfoApp(t, &infoEnv{sysinfo: si}, nil, "n1")
	a, _ = send(a, tea.WindowSizeMsg{Width: 120, Height: 24}, press("3"))
	if c := content(a); strings.Contains(c, "sensor-59") || !strings.Contains(c, "uptime") {
		t.Fatalf("want the first rows:\n%s", c)
	}
	a, _ = send(a, press("G"))
	if c := content(a); !strings.Contains(c, "sensor-59") {
		t.Fatalf("G does not reach the last sensor:\n%s", c)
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

func TestInventoryEmptyExplainsItself(t *testing.T) {
	a, _ := newInfoApp(t, &infoEnv{}, nil, "n1")
	a, cmd := send(a, press("2"))
	a = runAll(t, a, cmd)
	if c := content(a); !strings.Contains(c, "no files configured") {
		t.Fatalf("empty inventory has no explanation:\n%s", c)
	}
}

// A path added after the first fetch is missing from the cached contents.
func TestInventoryOpenFetchesMissingContents(t *testing.T) {
	env := &infoEnv{}
	a, _ := newInfoApp(t, env, nil, "n1")
	a, cmd := send(a, press("2"))
	a = runAll(t, a, cmd)
	a = typeAdd(a, "/etc/b")
	a, cmd = send(a, press("enter"))
	a, cmd = send(a, cmd())
	if c := content(a); !strings.Contains(c, "fetching") {
		t.Fatalf("no progress shown:\n%s", c)
	}
	a = runAll(t, a, cmd)
	if env.calls.Load() != 2 {
		t.Fatalf("calls after opening a missing path: %d, want 2", env.calls.Load())
	}
	if c := content(a); !strings.Contains(c, "no contents for /etc/b") {
		t.Fatalf("missing contents not reported:\n%s", c)
	}

	a = typeAdd(a, "/etc/a")                               // the fake returns this one, so it is cached
	a, _ = send(a, press("esc"), press("up"), press("up")) // esc gives the keys back to the table
	_, cmd = send(a, press("enter"))
	runAll(t, a, cmd)
	if env.calls.Load() != 2 {
		t.Fatalf("cached path fetched again: %d calls", env.calls.Load())
	}
}

func TestSplitPane(t *testing.T) {
	for _, tc := range []struct{ h, rows, table, pane int }{
		{30, 1, 2, 27},   // the table needs its header and one row
		{30, 50, 10, 19}, // a long table stops at a third
		{4, 5, 2, 1},
		{0, 0, 2, 1},
	} {
		if th, ph := splitPane(tc.h, tc.rows); th != tc.table || ph != tc.pane {
			t.Errorf("splitPane(%d, %d) = %d, %d, want %d, %d", tc.h, tc.rows, th, ph, tc.table, tc.pane)
		}
	}
}

// openFile opens Inventory and the contents pane of /etc/a, which the fake returns.
func openFile(t *testing.T, env *infoEnv) app {
	t.Helper()
	a, _ := newInfoApp(t, env, nil, "n1")
	a, cmd := send(a, press("2"))
	a = runAll(t, a, cmd)
	a = typeAdd(a, "/etc/a")
	a, _ = send(a, press("enter"))
	if !a.home.detail.paneOpen {
		t.Fatal("pane not open")
	}
	return a
}

func TestOpenPaneFillsTheDetail(t *testing.T) {
	a := openFile(t, &infoEnv{})
	if h := a.home.detail.pane.Height(); h < 15 { // of a 30 line terminal
		t.Fatalf("pane height %d", h)
	}
	if n := strings.Count(content(a), "\n") + 1; n > 30 {
		t.Fatalf("view is %d lines, taller than the terminal", n)
	}
	a, _ = send(a, press("esc"))
	if h := a.home.detail.table.Height(); h < 15 {
		t.Fatalf("table height %d after closing the pane", h)
	}
}

func TestOpenFileRefreshes(t *testing.T) {
	env := &infoEnv{}
	a := openFile(t, env)
	tick := func() {
		t.Helper()
		var cmd tea.Cmd
		a, cmd = send(a, tickMsg(time.Now()))
		a = runAll(t, a, cmd)
	}
	tick()
	if n := env.calls.Load(); n != 1 {
		t.Fatalf("refreshed before it was due: %d calls", n)
	}
	a.nextRefresh = time.Now()
	env.sysErr.Store(true)
	tick()
	tick() // a failure waits for the interval too
	if n := env.calls.Load(); n != 2 {
		t.Fatalf("calls after a due refresh: %d, want 2", n)
	}
	if c := content(a); a.flashText != "" || !strings.Contains(c, "fetch failed") || !strings.Contains(c, "alpha contents") {
		t.Fatalf("flash %q, failed refresh:\n%s", a.flashText, c)
	}
	a, _ = send(a, press("esc"))
	a.nextRefresh = time.Now()
	tick()
	if n := env.calls.Load(); n != 2 {
		t.Fatalf("refreshed a closed pane: %d calls", n)
	}
}

func TestRefreshKeepsScroll(t *testing.T) {
	a := openFile(t, &infoEnv{})
	d := &a.home.detail
	d.host.Files = map[string]string{"/etc/a": strings.Repeat("line\n", 100)}
	d.fillPane()
	d.pane.ScrollDown(20)
	d.fillPane()
	if got := d.pane.YOffset(); got != 20 {
		t.Fatalf("offset %d after a refresh, want 20", got)
	}
}

// The table shrinks when the pane opens; the opened event must stay on screen.
func TestOpenPaneKeepsRowVisible(t *testing.T) {
	var evs []*monitorv1.Event
	for i := range 40 {
		evs = append(evs, &monitorv1.Event{Id: int64(i + 1), NodeId: "n1", Ts: "2026-01-01T00:00:00Z", Message: fmt.Sprintf("msg-%02d", i+1), Data: "{}"})
	}
	a, _ := newInfoApp(t, &infoEnv{}, evs, "n1")
	a, _ = send(a, press("5"))
	for range 18 {
		a, _ = send(a, press("down"))
	}
	a, _ = send(a, press("enter"))
	if c := content(a); !strings.Contains(c, "msg-22") {
		t.Fatalf("sub-tab: opened row scrolled away:\n%s", c)
	}
	a.active = tabEventsLog
	for range 18 {
		a, _ = send(a, press("down"))
	}
	a, _ = send(a, press("enter"))
	if c := content(a); !strings.Contains(c, "msg-22") || a.events.pane.Height() < 15 {
		t.Fatalf("events tab: pane height %d:\n%s", a.events.pane.Height(), c)
	}
}
