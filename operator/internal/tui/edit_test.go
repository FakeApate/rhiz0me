package tui

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/console"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

// editEnv is a fake Monitor holding one config per node; a push stores it as desired
// and pending, as the real Monitor does for a node that has not applied it yet.
type editEnv struct {
	mu      sync.Mutex
	pushed  *monitorv1.NodeConfig
	pushErr error
	ids     []string
}

func (e *editEnv) node(id string) *monitorv1.Node {
	n := protoNode(id)
	n.Config = &monitorv1.NodeConfig{Ports: map[string]string{"22": "127.0.0.1:22"}, Inventory: []string{"/etc/a"}}
	if e.pushed != nil {
		n.Desired, n.Pending = e.pushed, true
	}
	return n
}

func newEditApp(t *testing.T, ids ...string) (app, *editEnv, *console.Core) {
	t.Helper()
	env := &editEnv{ids: ids}
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			env.mu.Lock()
			defer env.mu.Unlock()
			var ns []*monitorv1.Node
			for _, id := range env.ids {
				ns = append(ns, env.node(id))
			}
			return &monitorv1.ListNodesResponse{Nodes: ns}, nil
		},
		GetFn: func(r *monitorv1.GetNodeRequest) (*monitorv1.GetNodeResponse, error) {
			env.mu.Lock()
			defer env.mu.Unlock()
			return &monitorv1.GetNodeResponse{Node: env.node(r.GetId())}, nil
		},
		PushFn: func(r *monitorv1.PushConfigRequest) (*monitorv1.PushConfigResponse, error) {
			env.mu.Lock()
			defer env.mu.Unlock()
			if env.pushErr != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, env.pushErr)
			}
			env.pushed = r.GetConfig()
			return &monitorv1.PushConfigResponse{Config: r.GetConfig(), Pending: false}, nil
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
	waitFor(t, func() bool { s := core.Snapshot(); return s.Connected && len(s.Nodes) == len(ids) })
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{}, press("enter"))
	return a, env, core
}

// run executes cmd and feeds its message back to the app, a few levels deep.
func run(a app, cmd tea.Cmd) app {
	for i := 0; i < 4 && cmd != nil; i++ {
		done := make(chan tea.Msg, 1)
		go func(c tea.Cmd) { done <- c() }(cmd)
		var msg tea.Msg
		select {
		case msg = <-done:
		case <-time.After(300 * time.Millisecond): // a flash timer; nothing to deliver
			return a
		}
		if _, ok := msg.(tea.QuitMsg); ok {
			return a
		}
		a, cmd = send(a, msg)
	}
	return a
}

func stageCount(a app) int { return a.home.detail.stagedCount() }

func addPort(a app, port, target string) app {
	a, cmd := send(a, press("a"))
	a = run(a, cmd)
	a = typeText(a, port)
	a, _ = send(a, press("tab"))
	a = typeText(a, target)
	a, cmd = send(a, press("enter"))
	return run(a, cmd)
}

func TestAddPortAndPush(t *testing.T) {
	a, env, core := newEditApp(t, "n1")
	a = addPort(a, "8080", "127.0.0.1:3000")
	if a.overlay != nil || stageCount(a) != 1 || !strings.Contains(content(a), "staged add") {
		t.Fatalf("add not staged (overlay %v, count %d):\n%s", a.overlay, stageCount(a), content(a))
	}
	a, cmd := send(a, press("p"))
	a = run(a, cmd)
	env.mu.Lock()
	got := mapsClone(env.pushed.GetPorts())
	env.mu.Unlock()
	if len(got) != 2 || got["8080"] != "127.0.0.1:3000" || got["22"] != "127.0.0.1:22" {
		t.Fatalf("pushed ports %v", got)
	}
	waitFor(t, func() bool { return core.Snapshot().Nodes[0].Pending })
	a, _ = send(a, updateMsg{})
	if stageCount(a) != 0 || port(t, a.home.detail.rows, "8080").State != statePushed {
		t.Fatalf("after push: count %d, rows %v", stageCount(a), a.home.detail.rows)
	}
}

func mapsClone(m map[string]string) map[string]string { return maps.Clone(m) }

func TestInvalidTargetKeepsFormOpen(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a = addPort(a, "8080", "ftp://x:1")
	if a.overlay == nil || stageCount(a) != 0 {
		t.Fatalf("form closed or staged (count %d)", stageCount(a))
	}
	if c := content(a); !strings.Contains(c, "host:port") {
		t.Fatalf("no error text:\n%s", c)
	}
}

func TestEditAndRemovePort(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a, cmd := send(a, press("e"))
	a = run(a, cmd)
	a, _ = send(a, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}) // ctrl+u clears the field
	a = typeText(a, "127.0.0.1:2222")
	a, cmd = send(a, press("enter"))
	a = run(a, cmd)
	if !strings.Contains(content(a), "staged change") {
		t.Fatalf("no staged change:\n%s", content(a))
	}
	a, _ = send(a, press("x"))
	if !strings.Contains(content(a), "staged remove") {
		t.Fatalf("no staged remove:\n%s", content(a))
	}
}

func TestUndoRow(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a = addPort(a, "8080", "127.0.0.1:3000")
	a = addPort(a, "9090", "127.0.0.1:4000")
	if stageCount(a) != 2 {
		t.Fatalf("count %d", stageCount(a))
	}
	a, _ = send(a, press("u")) // row 22 is not staged: nothing to undo
	a, _ = send(a, press("down"), press("u"))
	if stageCount(a) != 1 {
		t.Fatalf("count %d after undo, want 1", stageCount(a))
	}
	a, _ = send(a, press("u")) // 9090 moved up under the cursor
	if stageCount(a) != 0 {
		t.Fatalf("count %d after second undo, want 0", stageCount(a))
	}
}

func TestUndoAll(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a = addPort(a, "8080", "127.0.0.1:3000")
	a, _ = send(a, press("x")) // removes row 22 (cursor 0)
	if stageCount(a) != 2 {
		t.Fatalf("count %d", stageCount(a))
	}
	a, _ = send(a, press("U"))
	c := content(a)
	if stageCount(a) != 0 || strings.Contains(c, "staged") || strings.Contains(c, "8080") {
		t.Fatalf("undo all left edits:\n%s", c)
	}
}

func TestInventoryAddRemove(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a, _ = send(a, press("2"))
	a, cmd := send(a, press("a"))
	a = run(a, cmd)
	a = typeText(a, "/etc/b")
	a, cmd = send(a, press("enter"))
	a = run(a, cmd)
	a, _ = send(a, press("x"))
	c := content(a)
	if stageCount(a) != 2 || !strings.Contains(c, "staged add") || !strings.Contains(c, "staged remove") {
		t.Fatalf("inventory edits:\n%s", c)
	}
}

func TestPushFailureKeepsStage(t *testing.T) {
	a, env, _ := newEditApp(t, "n1")
	env.mu.Lock()
	env.pushErr = errors.New("port 8080 refused")
	env.mu.Unlock()
	a = addPort(a, "8080", "127.0.0.1:3000")
	a, cmd := send(a, press("p"))
	a = run(a, cmd)
	if stageCount(a) != 1 {
		t.Fatalf("count %d, want 1", stageCount(a))
	}
	// The status bar shows the flash cut to leave the keys room.
	if c := content(a); !strings.Contains(c, "push failed") || !strings.Contains(a.flashText, "refused") {
		t.Fatalf("status bar lacks the error:\n%s", c)
	}
}

func TestDiscardDialogOnLeave(t *testing.T) {
	a, _, core := newEditApp(t, "n1", "n2")
	a = addPort(a, "8080", "127.0.0.1:3000")
	a, _ = send(a, press("esc")) // hand the keys back to the list
	a, cmd := send(a, press("down"))
	a = run(a, cmd)
	if a.overlay == nil || !strings.Contains(content(a), "discard 1 unsent changes?") {
		t.Fatalf("no discard dialog:\n%s", content(a))
	}
	if a.home.selected != "n1" {
		t.Fatalf("selection moved to %q", a.home.selected)
	}
	a, cmd = send(a, press("n"))
	a = run(a, cmd)
	if a.overlay != nil || a.home.selected != "n1" || stageCount(a) != 1 || core.Focused() != "n1" {
		t.Fatalf("n should keep node and stage (sel %q, count %d)", a.home.selected, stageCount(a))
	}
	a, cmd = send(a, press("down"))
	a = run(a, cmd)
	a, cmd = send(a, press("y"))
	a = run(a, cmd)
	if a.overlay != nil || a.home.selected != "n2" || stageCount(a) != 0 {
		t.Fatalf("y should move and clear (sel %q, count %d)", a.home.selected, stageCount(a))
	}
}

func TestCtrlCConfirmsStagedEdits(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a = addPort(a, "8080", "127.0.0.1:80")
	a, cmd := send(a, press("ctrl+c"))
	if cmd == nil {
		t.Fatal("ctrl+c returned no command")
	}
	if _, quit := cmd().(tea.QuitMsg); quit {
		t.Fatal("ctrl+c with staged edits quit without asking")
	}
	a = run(a, cmd)
	if a.overlay == nil {
		t.Fatal("ctrl+c with staged edits should ask first")
	}
}

func TestDiscardDialogOnQuit(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a = addPort(a, "8080", "127.0.0.1:3000")
	a, cmd := send(a, press("ctrl+c"))
	a = run(a, cmd)
	if a.overlay == nil || !strings.Contains(content(a), "discard 1 unsent changes?") {
		t.Fatalf("no discard dialog:\n%s", content(a))
	}
	a, cmd = send(a, press("n"))
	a = run(a, cmd)
	if a.overlay != nil || stageCount(a) != 1 {
		t.Fatal("n should stay")
	}
	a, cmd = send(a, press("ctrl+c"))
	a = run(a, cmd)
	_, cmd = send(a, press("y"))
	if cmd == nil {
		t.Fatal("y returned no command")
	}
	if _, ok := cmd().(confirmYesMsg); !ok {
		t.Fatal("y did not confirm")
	}
	_, cmd = send(a, confirmYesMsg{onYes: cmd().(confirmYesMsg).onYes})
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("confirmed quit does not quit")
	}
}

func TestNodeRemovedDropsStage(t *testing.T) {
	a, _, core := newEditApp(t, "n1", "n2")
	a = addPort(a, "8080", "127.0.0.1:3000")
	a, cmd0 := send(a, press("a")) // a form is open when the node goes
	a = run(a, cmd0)
	if a.overlay == nil {
		t.Fatal("form did not open")
	}
	// A roster change that drops n1: replace the core's view of the world.
	gone := core.Snapshot()
	gone.Nodes = gone.Nodes[1:]
	a.snap = gone
	var cmd tea.Cmd
	a, cmd = send(a, tickMsg(time.Now()))
	_ = cmd
	if a.overlay != nil {
		t.Fatal("form for the removed node is still open")
	}
	if a.home.focus == paneDetail || stageCount(a) != 0 {
		t.Fatalf("detail open %v, count %d", a.home.focus == paneDetail, stageCount(a))
	}
	if c := content(a); !strings.Contains(c, "n1") || !strings.Contains(c, "removed") {
		t.Fatalf("status bar lacks the removal notice:\n%s", c)
	}
}

func TestConfigErrorShown(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	n := a.home.snap.Nodes[0]
	n.ConfigError = "bad port map"
	a.home.snap.Nodes[0] = n
	a.home.applyFilter()
	for _, k := range []string{"1", "2"} {
		a, _ = send(a, press(k))
		if !strings.Contains(content(a), "bad port map") {
			t.Fatalf("tab %s lacks the config error:\n%s", k, content(a))
		}
	}
}

func TestEditsRefusedWhilePushing(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a = addPort(a, "8080", "127.0.0.1:3000")
	a, _ = send(a, press("p")) // the result is never delivered
	if !strings.Contains(content(a), "pushing") {
		t.Fatalf("header lacks pushing:\n%s", content(a))
	}
	a, cmd := send(a, press("a"))
	a = run(a, cmd)
	if a.overlay != nil || stageCount(a) != 1 || !strings.Contains(content(a), "push in progress") {
		t.Fatalf("edit not refused (overlay %v, count %d)", a.overlay, stageCount(a))
	}
	a, _ = send(a, pushDoneMsg{id: "n1", err: errors.New("x")})
	a, cmd = send(a, press("a"))
	a = run(a, cmd)
	if a.overlay == nil {
		t.Fatal("edits still refused after the push finished")
	}
}

func TestFilterWithStagedEditsAsks(t *testing.T) {
	a, _, _ := newEditApp(t, "n1", "n2")
	a = addPort(a, "8080", "127.0.0.1:3000")
	a, _ = send(a, press("esc"))
	a, cmd := send(a, press("/"))
	a = run(a, cmd)
	if a.overlay == nil || a.home.filtering || !strings.Contains(content(a), "discard 1 unsent changes?") {
		t.Fatalf("no dialog:\n%s", content(a))
	}
	a, cmd = send(a, press("n"))
	a = run(a, cmd)
	if a.overlay != nil || a.home.filtering || stageCount(a) != 1 {
		t.Fatal("n should keep the stage and not filter")
	}
	a, cmd = send(a, press("/"))
	a = run(a, cmd)
	a, cmd = send(a, press("y"))
	a = run(a, cmd)
	if a.overlay != nil || !a.home.filtering || stageCount(a) != 0 {
		t.Fatalf("y should open the filter and clear the stage (filtering %v, count %d)", a.home.filtering, stageCount(a))
	}
}

func TestCancelledFormLeavesNoFrozenBase(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a, cmd := send(a, press("a"))
	a = run(a, cmd)
	a, cmd = send(a, press("esc"))
	a = run(a, cmd)
	if a.home.detail.stage != nil {
		t.Fatal("empty stage kept after cancel")
	}
	snap := a.snap
	snap.Nodes = append([]console.NodeView(nil), snap.Nodes...)
	snap.Nodes[0].Config = console.ConfigView{Ports: map[string]string{"22": "10.9.8.7:22"}}
	a.home.setSnapshot(snap)
	if c := content(a); !strings.Contains(c, "10.9.8.7:22") {
		t.Fatalf("row keeps the old value:\n%s", c)
	}
}

func TestRemoveThenUndoDropsStage(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a, _ = send(a, press("x"), press("u"))
	if a.home.detail.stage != nil {
		t.Fatal("empty stage kept after undo")
	}
}

func TestHelpListsScreenKeys(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a, _ = send(a, press("?"))
	c := content(a)
	for _, w := range []string{"mint", "builds", "events", "push", "undo all"} {
		if !strings.Contains(c, w) {
			t.Fatalf("help lacks %q:\n%s", w, c)
		}
	}
}

func TestHelpGroupsListTheirOwnKeys(t *testing.T) {
	o := newHelpOverlay(newKeyMap(), 40)
	var names []string
	for _, g := range o.groups {
		names = append(names, g.name)
	}
	if strings.Join(names, ",") != "Global,Dashboard,Events,Builds,Build" {
		t.Fatalf("groups %v", names)
	}
	want := map[string][]string{
		"Global":    {"quit", "close tab", "next tab", "m         mint", "esc/q     back"},
		"Dashboard": {"open", "mint", "download", "1-5       sub-tab", "undo all", "push", "focus", "shift+←/→ scroll", "ctrl+f/b  page", "g/G       top/bottom"},
		"Events":    {"data", "open node", "filter"},
		"Builds":    {"open", "refresh"},
		"Build":     {"scroll", "open node", "close"},
	}
	for _, g := range o.groups {
		blk := sgr.ReplaceAllString(g.block(), "")
		if !strings.HasPrefix(blk, g.name+"\n") {
			t.Fatalf("%s lacks its heading:\n%s", g.name, blk)
		}
		if strings.Contains(blk, "jump to tab") {
			t.Fatalf("%s still says jump to tab:\n%s", g.name, blk)
		}
		for _, w := range want[g.name] {
			if !strings.Contains(blk, w) {
				t.Fatalf("%s lacks %q:\n%s", g.name, w, blk)
			}
		}
	}
}

func TestHelpFitsSmallTerminal(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a, _ = send(a, tea.WindowSizeMsg{Width: 80, Height: 24}, press("?"))
	o, ok := a.overlay.(helpOverlay)
	if !ok {
		t.Fatal("help did not open")
	}
	body := sgr.ReplaceAllString(o.View().Content, "")
	for _, g := range o.groups {
		if !strings.Contains(body, g.name) {
			t.Fatalf("help body lacks heading %q:\n%s", g.name, body)
		}
	}
	c := plain(a)
	for _, w := range []string{"Global", "scroll", "refresh", "data", "sub-tab", "quit"} {
		if !strings.Contains(c, w) {
			t.Fatalf("clipped at 80x24, lacks %q:\n%s", w, c)
		}
	}
	// The dialog's right border is on screen when the framed dialog fits the width.
	if w := lipgloss.Width(frameDialog(o)); w > 80 {
		t.Fatalf("dialog is %d columns wide at 80x24:\n%s", w, c)
	}
	if hgt := lipgloss.Height(frameDialog(o)); hgt > 24 {
		t.Fatalf("dialog is %d rows tall at 80x24:\n%s", hgt, c)
	}
}

func TestPortsKeyHint(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	if c := content(a); !strings.Contains(c, "a add  e edit  x remove") {
		t.Fatalf("no hint:\n%s", c)
	}
}

func TestSpinnerTicksReachHomeBehindOverlay(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a.fetching[fetchKey{"n1", a.home.detail.tab}] = true
	a, _ = send(a, press("?"))
	_, cmd := send(a, a.home.detail.spin.Tick())
	if cmd == nil {
		t.Fatal("spinner stalled behind the overlay")
	}
}

func TestCtrlCOverOverlayAsksThenQuits(t *testing.T) {
	a, _, _ := newEditApp(t, "n1")
	a = addPort(a, "8080", "127.0.0.1:80")
	a, _ = send(a, press("?"))
	if a.overlay == nil {
		t.Fatal("help did not open")
	}
	a, cmd := send(a, press("ctrl+c"))
	a = run(a, cmd)
	if _, ok := a.overlay.(confirmDialog); !ok {
		t.Fatalf("ctrl+c over help should ask, overlay %T", a.overlay)
	}
	_, cmd = send(a, press("ctrl+c"))
	if cmd == nil {
		t.Fatal("second ctrl+c returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("second ctrl+c should quit")
	}
}
