package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/console"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before deadline")
}

func press(s string) tea.KeyPressMsg {
	switch s {
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+d":
		return tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+w":
		return tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

// send applies msgs in order and returns the resulting app and the last command.
func send(a app, msgs ...tea.Msg) (app, tea.Cmd) {
	var cmd tea.Cmd
	for _, msg := range msgs {
		var m tea.Model
		m, cmd = a.Update(msg)
		a = m.(app)
	}
	return a, cmd
}

func typeText(a app, s string) app {
	for _, r := range s {
		a, _ = send(a, press(string(r)))
	}
	return a
}

func content(a app) string { return a.View().Content }

var sgr = regexp.MustCompile("\x1b\\[[0-9;]*m")

// plain is the view without colours; the underlined active tab is styled rune by rune.
func plain(a app) string { return sgr.ReplaceAllString(content(a), "") }

func protoNode(id string) *monitorv1.Node {
	return &monitorv1.Node{
		Record:       &factoryv1.ProvisioningRecord{Id: id, Lifecycle: factoryv1.Lifecycle_LIFECYCLE_ACTIVE},
		Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE,
	}
}

// startCore runs a Core over a fake Monitor whose roster is ids and whose telemetry
// stream stays open, then waits until the core holds every node.
func startCore(t *testing.T, ids ...string) *console.Core {
	t.Helper()
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			var ns []*monitorv1.Node
			for _, id := range ids {
				ns = append(ns, protoNode(id))
			}
			return &monitorv1.ListNodesResponse{Nodes: ns}, nil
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
	return core
}

func TestAppStartsWithMonitorDown(t *testing.T) {
	core := console.New(client.NewMonitor("https://127.0.0.1:1", mtlstest.ID))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)
	select {
	case <-core.Updates():
	case <-time.After(3 * time.Second):
		t.Fatal("no update from core")
	}
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	if c := content(a); !strings.Contains(c, "monitor unreachable, retrying") {
		t.Fatalf("status bar missing unreachable notice:\n%s", c)
	}
	if len(a.home.nodes) != 0 {
		t.Fatalf("list not empty: %d rows", len(a.home.nodes))
	}
	_, cmd := send(a, press("ctrl+c"))
	if cmd == nil {
		t.Fatal("ctrl+c returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("ctrl+c does not quit")
	}
}

func TestStaleListWhenDisconnected(t *testing.T) {
	drop := make(chan struct{})
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{protoNode("n1")}}, nil
		},
		WatchTelemetryFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
			_ = s.Send(&monitorv1.WatchTelemetryResponse{})
			select {
			case <-drop:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	core := console.New(client.NewMonitor(addr, mtlstest.ID), console.WithRetryBackoff(time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go core.Run(ctx)
	waitFor(t, func() bool { s := core.Snapshot(); return s.Connected && len(s.Nodes) == 1 })

	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	if c := plain(a); strings.Contains(c, "Nodes (stale)") {
		t.Fatalf("connected list marked stale:\n%s", c)
	}
	close(drop)
	waitFor(t, func() bool { return !core.Snapshot().Connected })
	a, _ = send(a, updateMsg{})
	c := plain(a)
	if !strings.Contains(c, "Nodes (stale)") || !strings.Contains(c, "n1") {
		t.Fatalf("disconnected list should keep n1 and read stale:\n%s", c)
	}
}

func TestHomeSelectFocusesCore(t *testing.T) {
	core := startCore(t, "n1", "n2")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	if got := core.Focused(); got != "n1" {
		t.Fatalf("focused = %q, want n1", got)
	}
	a, _ = send(a, press("down"))
	if got := core.Focused(); got != "n2" {
		t.Fatalf("focused = %q, want n2", got)
	}
	if a.home.selected != "n2" {
		t.Fatalf("selected = %q", a.home.selected)
	}
}

func TestNarrowLayoutSwapsPanes(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 80, Height: 30}, updateMsg{})
	c := plain(a)
	if !strings.Contains(c, "Nodes") || strings.Contains(c, "Ports") {
		t.Fatalf("narrow view should show the list only:\n%s", c)
	}
	if core.Focused() != "" {
		t.Fatalf("list-only view focuses %q", core.Focused())
	}
	a, _ = send(a, press("enter"))
	c = plain(a)
	if strings.Contains(c, "Nodes") || !strings.Contains(c, "Ports") {
		t.Fatalf("enter should show the detail only:\n%s", c)
	}
	if core.Focused() != "n1" {
		t.Fatalf("detail focuses %q, want n1", core.Focused())
	}
	a, _ = send(a, press("esc"))
	c = plain(a)
	if !strings.Contains(c, "Nodes") || strings.Contains(c, "Ports") {
		t.Fatalf("esc should return to the list:\n%s", c)
	}
	if core.Focused() != "" {
		t.Fatalf("closed detail still focuses %q", core.Focused())
	}
	a, _ = send(a, tea.WindowSizeMsg{Width: 120, Height: 30})
	c = plain(a)
	if !strings.Contains(c, "Nodes") || !strings.Contains(c, "Ports") {
		t.Fatalf("wide view should show both panes:\n%s", c)
	}
}

func TestTinyTerminalDoesNotPanic(t *testing.T) {
	core := startCore(t, "n1", "n2")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 20, Height: 5}, updateMsg{})
	_ = content(a)
	a, _ = send(a, press("enter"), press("tab"), press("?"))
	_ = content(a)
	a, _ = send(a, tea.WindowSizeMsg{Width: 0, Height: 0})
	_ = content(a)
}

func TestTableActionLettersDoNotMove(t *testing.T) {
	core := startCore(t, "n1", "n2", "n3")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{}, press("down"))
	for _, k := range []string{"b", "u", "d", "f", " "} {
		a, _ = send(a, press(k))
		if a.home.selected != "n2" {
			t.Fatalf("%q moved the list cursor to %q", k, a.home.selected)
		}
	}
	a, _ = send(a, press("enter"), press("down"))
	for _, k := range []string{"b", "u", "d"} {
		before := a.home.detail.table.Cursor()
		a, _ = send(a, press(k))
		if a.home.detail.table.Cursor() != before {
			t.Fatalf("%q moved the detail cursor", k)
		}
	}
}

func TestNonKeyMessagesReachHome(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{}, press("/"))
	// The focused filter asks for a blink; the resulting message must reach it and
	// produce the next blink rather than be dropped.
	blink := a.home.filter.Focus()
	if blink == nil {
		t.Fatal("focused filter returned no blink command")
	}
	if _, cmd := send(a, blink()); cmd == nil {
		t.Fatal("blink message did not reach the filter")
	}
}

func TestOverlayReturningOtherModelCloses(t *testing.T) {
	a := newApp(Deps{Core: console.New(client.NewMonitor("https://127.0.0.1:1", mtlstest.ID))})
	a = a.withOverlay(badOverlay{})
	a, _ = send(a, press("x"))
	if a.overlay != nil {
		t.Fatal("overlay that returned a non-overlay model stayed open")
	}
}

type badOverlay struct{ helpOverlay }

func (badOverlay) Update(tea.Msg) (tea.Model, tea.Cmd) { return nil, nil }

func TestFilterNarrowsList(t *testing.T) {
	core := startCore(t, "abc1", "abc2", "zzz")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	a, _ = send(a, press("/"))
	a = typeText(a, "abc")
	a, _ = send(a, press("enter"))
	if got := ids(a.home.nodes); len(got) != 2 || got[0] != "abc1" || got[1] != "abc2" {
		t.Fatalf("filtered rows = %v", got)
	}
	if strings.Contains(content(a), "zzz") {
		t.Fatal("filtered-out row still rendered")
	}
	// ctrl+c after the filter closes quits rather than typing.
	if _, cmd := send(a, press("ctrl+c")); cmd == nil {
		t.Fatal("ctrl+c after filter should quit")
	}
	a, _ = send(a, press("esc"))
	if got := ids(a.home.nodes); len(got) != 3 {
		t.Fatalf("esc should clear the filter, rows = %v", got)
	}
}

func TestDetailSubTabKeys(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	for _, w := range []tab{tabInventory, tabSysinfo, tabHealth, tabEvents, tabPorts} {
		a, _ = send(a, press("]"))
		if a.home.detail.tab != w {
			t.Fatalf("] = %v, want %v", a.home.detail.tab, w)
		}
	}
	a, _ = send(a, press("["))
	if a.home.detail.tab != tabEvents {
		t.Fatalf("[ = %v, want events", a.home.detail.tab)
	}
	a, _ = send(a, press("3"))
	if a.home.detail.tab != tabSysinfo {
		t.Fatalf("3 = %v, want sysinfo", a.home.detail.tab)
	}
	if !strings.Contains(content(a), "[Sysinfo]") {
		t.Fatal("active tab not marked")
	}
	a, _ = send(a, press("tab"))
	if a.home.detail.tab != tabSysinfo {
		t.Fatalf("tab changed the sub-tab to %v", a.home.detail.tab)
	}
}

func TestQDoesNotQuit(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	_, cmd := send(a, press("q"))
	if cmd == nil {
		return
	}
	out := make(chan tea.Msg, 1)
	go func() { out <- cmd() }()
	select {
	case m := <-out:
		if _, quit := m.(tea.QuitMsg); quit {
			t.Fatal("q quit the app")
		}
	case <-time.After(200 * time.Millisecond): // a blocking cmd is not a quit
	}
}

func TestQBacksOutLikeEsc(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{}, press("enter"))
	if a.home.focus != paneDetail {
		t.Fatal("enter should focus the detail")
	}
	a, _ = send(a, press("q"))
	if a.home.focus != paneList {
		t.Fatal("q should return focus to the list")
	}
}

func TestArrowsMoveFocus(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	for _, k := range []string{"right", "l"} {
		a, _ = send(a, press(k))
		if a.home.focus != paneDetail {
			t.Fatalf("%s did not focus the detail", k)
		}
		a, _ = send(a, press("left"))
		if a.home.focus != paneList {
			t.Fatal("left did not focus the list")
		}
	}
}

func TestHalfPageKeys(t *testing.T) {
	km := tableKeys()
	if !key.Matches(press("ctrl+d"), km.HalfPageDown) || !key.Matches(press("ctrl+u"), km.HalfPageUp) {
		t.Fatal("ctrl+d/ctrl+u do not page")
	}
}

func TestEmptyFleetHint(t *testing.T) {
	core := startCore(t)
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	if !strings.Contains(content(a), "no nodes yet, press m to mint one") {
		t.Fatalf("no empty hint:\n%s", content(a))
	}
}

func TestHelpOverlayOpensAndCloses(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	a, _ = send(a, press("?"))
	if a.overlay == nil || !strings.Contains(content(a), "Keys") {
		t.Fatalf("? should open the keys overlay:\n%s", content(a))
	}
	// Keys go to the overlay, not the home screen.
	a, cmd := send(a, press("q"))
	if cmd == nil {
		t.Fatal("overlay key returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); ok {
		t.Fatal("q in the overlay quit the app")
	}
	a, _ = send(a, cmd())
	if a.overlay != nil {
		t.Fatal("overlay still open")
	}
}

func TestFlashClearsAfterTimeout(t *testing.T) {
	a := newApp(Deps{Core: console.New(client.NewMonitor("https://127.0.0.1:1", mtlstest.ID))})
	a, _ = send(a, tea.WindowSizeMsg{Width: 120, Height: 30})
	cmd := a.flash("push failed", true)
	if !strings.Contains(content(a), "push failed") {
		t.Fatal("flash not shown")
	}
	stale := clearFlashMsg{seq: a.flashSeq - 1}
	a, _ = send(a, stale)
	if !strings.Contains(content(a), "push failed") {
		t.Fatal("an older clear removed a newer flash")
	}
	if cmd == nil {
		t.Fatal("flash returned no clear command")
	}
	a, _ = send(a, clearFlashMsg{seq: a.flashSeq})
	if strings.Contains(content(a), "push failed") {
		t.Fatal("flash not cleared")
	}
}

func TestStatusBarFactory(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 10, 0, time.UTC)
	got := statusText(console.Snapshot{Connected: true, LastSyncedAt: "2026-01-01T00:00:06Z"}, now)
	if !strings.Contains(got, "factory: synced 4s ago") {
		t.Fatalf("got %q", got)
	}
	got = statusText(console.Snapshot{Connected: true, FactorySyncError: "boom", LastSyncedAt: "2026-01-01T00:00:06Z"}, now)
	if !strings.Contains(got, "factory: boom") || strings.Contains(got, "synced") {
		t.Fatalf("got %q", got)
	}
}

func TestConnectingBeforeFirstAttempt(t *testing.T) {
	core := console.New(client.NewMonitor("https://127.0.0.1:1", mtlstest.ID)) // never started
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30})
	c := content(a)
	if !strings.Contains(c, "connecting") || strings.Contains(c, "unreachable") || strings.Contains(c, "(stale)") {
		t.Fatalf("status bar:\n%s", c)
	}
}

func TestPaneKeysLeaveActionLettersFree(t *testing.T) {
	km := paneKeys()
	for _, k := range []string{"b", "d", "u", "f", " "} {
		if key.Matches(press(k), km.PageUp, km.PageDown, km.HalfPageUp, km.HalfPageDown) {
			t.Fatalf("%q still scrolls the pane", k)
		}
	}
}

func TestOnlyFocusedPaneTableIsFocused(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	if !a.home.list.Focused() || a.home.detail.table.Focused() {
		t.Fatal("list should be the only focused table at start")
	}
	a, _ = send(a, press("enter"))
	if a.home.list.Focused() || !a.home.detail.table.Focused() {
		t.Fatal("enter should move focus to the detail table only")
	}
}

func TestFilterAcceptsQ(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{}, press("/"))
	a = typeText(a, "qq")
	if !a.home.filtering || a.home.filter.Value() != "qq" {
		t.Fatalf("filtering=%v value=%q", a.home.filtering, a.home.filter.Value())
	}
}

func TestDashboardBackLadder(t *testing.T) {
	core := startCore(t, "n1", "n2")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{}, press("/"))
	a = typeText(a, "n")
	a, _ = send(a, press("enter"), press("enter")) // apply the filter, focus the detail
	a.home.detail.paneOpen = true
	a, _ = send(a, press("q"))
	if a.home.detail.paneOpen || a.home.focus != paneDetail {
		t.Fatal("q should close the data pane first")
	}
	a, _ = send(a, press("q"))
	if a.home.focus != paneList || a.home.filter.Value() != "n" {
		t.Fatal("q should focus the list, keeping the filter")
	}
	a, _ = send(a, press("q"))
	if a.home.filter.Value() != "" {
		t.Fatal("q should clear the filter")
	}
	a, _ = send(a, press("q"))
	if a.home.focus != paneList || a.active != tabDashboard || !strings.Contains(plain(a), closeHint) {
		t.Fatal("q on a bare list should only show the close hint")
	}
}

func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		_, ok := msg.(tea.QuitMsg)
		return ok
	case <-time.After(200 * time.Millisecond): // a timer is not a quit
		return false
	}
}

func TestSecondEscCloses(t *testing.T) {
	for _, top := range []int{tabDashboard, tabEventsLog, tabBuildsList} {
		a := mouseApp(t, 120, 30, "n1")
		a.active = top
		a, cmd := send(a, press("esc"))
		if quits(cmd) || !strings.Contains(plain(a), closeHint) {
			t.Fatalf("tab %d: the first esc should only show the hint:\n%s", top, plain(a))
		}
		if _, cmd = send(a, press("esc")); !quits(cmd) {
			t.Fatalf("tab %d: the second esc should quit", top)
		}
	}
}

func TestCloseHintDisarms(t *testing.T) {
	for name, between := range map[string]func(a app) tea.Msg{
		"another key":   func(app) tea.Msg { return press("down") },
		"the timeout":   func(a app) tea.Msg { return clearFlashMsg{seq: a.flashSeq} },
		"other message": func(app) tea.Msg { return flashMsg{text: "pushed"} },
	} {
		a := mouseApp(t, 120, 30, "n1")
		a, _ = send(a, press("esc"))
		a, _ = send(a, between(a))
		if strings.Contains(plain(a), closeHint) {
			t.Errorf("%s: the hint is still shown", name)
		}
		if _, cmd := send(a, press("esc")); quits(cmd) {
			t.Errorf("%s: esc quit without a hint on screen", name)
		}
	}
}

func TestSecondEscAsksOnStagedEdits(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1")
	a.home.detail.stage = newStaged(*a.home.node())
	_ = a.home.detail.stage.setPort("8080", "h:1", 80)
	a, cmd := send(a, press("esc"), press("esc"))
	if quits(cmd) {
		t.Fatal("quit with unsent edits")
	}
	a, _ = send(a, cmd())
	if _, ok := a.overlay.(confirmDialog); !ok {
		t.Fatalf("overlay %v, want the discard question", a.overlay)
	}
}

func TestPagingKeys(t *testing.T) {
	tk, pk := tableKeys(), paneKeys()
	for _, c := range []struct {
		k string
		b key.Binding
	}{
		{"ctrl+d", tk.HalfPageDown}, {"ctrl+u", tk.HalfPageUp},
		{"ctrl+d", pk.HalfPageDown}, {"ctrl+u", pk.HalfPageUp},
		{"ctrl+f", tk.PageDown}, {"ctrl+b", tk.PageUp},
		{"ctrl+f", pk.PageDown}, {"ctrl+b", pk.PageUp},
		{"shift+left", pk.Left}, {"shift+right", pk.Right},
	} {
		m := press(c.k)
		switch c.k {
		case "ctrl+f":
			m = tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl}
		case "ctrl+b":
			m = tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}
		case "shift+left":
			m = tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}
		case "shift+right":
			m = tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift}
		}
		if !key.Matches(m, c.b) {
			t.Fatalf("%s does not match", c.k)
		}
	}
	if key.Matches(press("left"), pk.Left) || key.Matches(press("right"), pk.Right) {
		t.Fatal("plain arrows must not scroll the pane")
	}
}

func TestQOnBareEventsStays(t *testing.T) {
	a, _ := newInfoApp(t, &infoEnv{}, testEvents(), "n1")
	a, _ = send(a, press("E"))
	if a.active != tabEventsLog {
		t.Fatal("E did not focus events")
	}
	for _, k := range []string{"q", "esc"} {
		a, _ = send(a, press(k))
		if a.active != tabEventsLog {
			t.Fatalf("%s moved to tab %d", k, a.active)
		}
	}
}

func TestTabCyclesFixedTabs(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	for _, want := range []int{tabEventsLog, tabBuildsList, tabDashboard} {
		a, _ = send(a, press("tab"))
		if a.active != want {
			t.Fatalf("tab: active %d, want %d", a.active, want)
		}
	}
	a, _ = send(a, press("shift+tab"))
	if a.active != tabBuildsList {
		t.Fatalf("shift+tab: active %d", a.active)
	}
	bar := strings.SplitN(plain(a), "\n", 2)[0]
	for _, title := range []string{"Dashboard", "Events", "Builds"} {
		if !strings.Contains(bar, title) {
			t.Fatalf("tab bar %q lacks %s", bar, title)
		}
	}
}

func TestEventsFilterAcceptsQ(t *testing.T) {
	a, _ := newInfoApp(t, &infoEnv{}, testEvents(), "n1")
	a, _ = send(a, press("E"), press("/"))
	a = typeText(a, "qq")
	if !a.events.filtering || a.events.filter.Value() != "qq" {
		t.Fatalf("filtering=%v value=%q", a.events.filtering, a.events.filter.Value())
	}
}

func TestFilterKeepsKeysLiteral(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{}, press("/"))
	a = typeText(a, "q[1hE")
	if a.home.filter.Value() != "q[1hE" || a.active != tabDashboard || a.home.detail.tab != tabPorts {
		t.Fatalf("filter %q, active %d, sub-tab %v", a.home.filter.Value(), a.active, a.home.detail.tab)
	}
}

func TestFooterShowsTabKeys(t *testing.T) {
	core := startCore(t, "n1")
	a, _ := send(newApp(Deps{Core: core}), tea.WindowSizeMsg{Width: 160, Height: 30}, updateMsg{})
	if c := plain(a); !strings.Contains(c, "/ filter") || strings.Contains(c, "r refresh") {
		t.Fatalf("dashboard footer:\n%s", c)
	}
	a.active = tabBuildsList // "b" needs a Monitor
	if c := plain(a); !strings.Contains(c, "r refresh") || strings.Contains(c, "R revoke") {
		t.Fatalf("builds footer:\n%s", c)
	}
}

// lineOf is the screen line holding s, so the tests follow the real layout.
func lineOf(t *testing.T, a app, s string) int {
	t.Helper()
	for i, l := range strings.Split(plain(a), "\n") {
		if strings.Contains(l, s) {
			return i
		}
	}
	t.Fatalf("%q not on screen:\n%s", s, plain(a))
	return 0
}

func mouseApp(t *testing.T, w, h int, ids ...string) app {
	t.Helper()
	a, _ := send(newApp(Deps{Core: startCore(t, ids...)}), tea.WindowSizeMsg{Width: w, Height: h}, updateMsg{})
	return a
}

func click(a app, x, y int, b tea.MouseButton) app {
	a, _ = send(a, tea.MouseClickMsg{X: x, Y: y, Button: b})
	return a
}

func TestClickSelectsRow(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1", "n2", "n3")
	a = click(a, 5, lineOf(t, a, "n3"), tea.MouseLeft)
	if a.home.list.Cursor() != 2 || a.home.selected != "n3" {
		t.Fatalf("cursor %d, selected %q", a.home.list.Cursor(), a.home.selected)
	}
}

func TestClickDetailRowFocusesDetail(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1")
	a = click(a, 60, 10, tea.MouseLeft)
	if a.home.focus != paneDetail {
		t.Fatal("a click in the detail should focus it")
	}
	a = click(a, 5, lineOf(t, a, "active"), tea.MouseLeft)
	if a.home.focus != paneList {
		t.Fatal("a click on a list row should focus the list")
	}
}

func TestClickDetailTabSwitches(t *testing.T) {
	for _, w := range []int{120, 80} { // the detail beside the list, then in its place
		a := mouseApp(t, w, 30, "n1")
		a, _ = send(a, press("enter"))
		y := lineOf(t, a, "Inventory")
		line := strings.Split(plain(a), "\n")[y]
		for want := tabCount - 1; want >= 0; want-- {
			name := want.String()
			x := lipgloss.Width(line[:strings.Index(line, name)])
			for _, at := range []int{x - 1, x + lipgloss.Width(name)} { // both edges of the label
				a.home.detail.setTab((want + 1) % tabCount)
				a = click(a, at, y, tea.MouseLeft)
				if a.home.detail.tab != want {
					t.Errorf("width %d: click at %d shows %s, want %s", w, at, a.home.detail.tab, name)
				}
			}
		}
		a = click(a, w-3, y, tea.MouseLeft) // right of the last label
		if a.home.detail.tab != 0 {
			t.Errorf("width %d: a click beside the tabs switched to %s", w, a.home.detail.tab)
		}
	}
}

func TestClickTabSwitches(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1")
	x := lipgloss.Width("Dashboard") + 4 + 1 // inside "Events"
	a = click(a, x, 0, tea.MouseLeft)
	if a.active != tabEventsLog {
		t.Fatalf("active %d", a.active)
	}
	a = click(a, 1, 1, tea.MouseLeft) // the rule line still counts as the bar
	if a.active != tabDashboard {
		t.Fatalf("active %d", a.active)
	}
}

func TestMiddleClickClosesFinishedTab(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1")
	a, _ = send(a, openBuildMsg{jobID: "j1", nodeID: "n1", state: "succeeded"})
	x := 0
	for _, ti := range a.tabs()[:firstBuildTab] {
		x += lipgloss.Width(ti.title()) + 4
	}
	a.buildTabs[0].following = true
	a = click(a, x+2, 0, tea.MouseMiddle)
	if len(a.buildTabs) != 1 {
		t.Fatal("a running build tab should refuse to close")
	}
	a.buildTabs[0].stop()
	a = click(a, x+2, 0, tea.MouseMiddle)
	if len(a.buildTabs) != 0 {
		t.Fatalf("%d build tabs", len(a.buildTabs))
	}
}

func TestWheelScrollsListPane(t *testing.T) {
	ids := make([]string, 40)
	for i := range ids {
		ids[i] = fmt.Sprintf("node-%02d", i)
	}
	a := mouseApp(t, 120, 20, ids...)
	a, _ = send(a, tea.MouseWheelMsg{X: 5, Y: 6, Button: tea.MouseWheelDown})
	if a.home.list.Cursor() != 3 {
		t.Fatalf("cursor %d", a.home.list.Cursor())
	}
	a, _ = send(a, tea.MouseWheelMsg{X: 5, Y: 6, Button: tea.MouseWheelUp})
	if a.home.list.Cursor() != 0 {
		t.Fatalf("cursor %d", a.home.list.Cursor())
	}
}

func TestClickAfterScrollUsesOffset(t *testing.T) {
	ids := make([]string, 40)
	for i := range ids {
		ids[i] = fmt.Sprintf("node-%02d", i)
	}
	a := mouseApp(t, 120, 20, ids...)
	a, _ = send(a, press("G"))
	a = click(a, 5, lineOf(t, a, "node-30"), tea.MouseLeft)
	if a.home.selected != "node-30" {
		t.Fatalf("selected %q", a.home.selected)
	}
}

func TestClickEventsRow(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1")
	a, _ = send(a, press("E"))
	a.events.setEvents([]console.EventView{{ID: 1, Type: "alpha"}, {ID: 2, Type: "bravo"}, {ID: 3, Type: "charlie"}})
	a = click(a, 5, lineOf(t, a, "alpha"), tea.MouseLeft)
	if a.events.table.Cursor() != 2 { // newest first
		t.Fatalf("cursor %d", a.events.table.Cursor())
	}
}

func TestClickUnderOverlayIgnored(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1", "n2", "n3")
	a, _ = send(a, press("?"))
	a = click(a, 5, 6, tea.MouseLeft)
	a, _ = send(a, tea.MouseWheelMsg{X: 5, Y: 6, Button: tea.MouseWheelDown})
	if a.overlay == nil || a.home.list.Cursor() != 0 {
		t.Fatalf("overlay %v, cursor %d", a.overlay, a.home.list.Cursor())
	}
}

func TestClickClosesNotices(t *testing.T) {
	for name, tc := range map[string]struct {
		o      overlay
		closes bool
	}{
		"help":            {newHelpOverlay(newKeyMap(), 30), true},
		"download result": {&downloadDialog{done: "/tmp/node"}, true},
		"download form":   {newDownloadDialog(nil, console.NodeView{ID: "n1"}), false},
		"confirm":         {confirmDialog{question: "sure?"}, false},
		"revoke":          {&revokeDialog{id: "n1"}, false},
	} {
		a := mouseApp(t, 120, 30, "n1", "n2").withOverlay(tc.o)
		a, cmd := send(a, tea.MouseClickMsg{X: 5, Y: 6, Button: tea.MouseLeft})
		a = runAllCmds(a, cmd)
		if closed := a.overlay == nil; closed != tc.closes {
			t.Errorf("%s: closed = %v, want %v", name, closed, tc.closes)
		}
		if a.home.list.Cursor() != 0 {
			t.Errorf("%s: the click reached the list below", name)
		}
	}
}

func TestMouseOnStagedEditsAsks(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1", "n2")
	a.home.detail.stage = newStaged(*a.home.node())
	_ = a.home.detail.stage.setPort("8080", "h:1", 80)
	a, cmd := send(a, tea.MouseClickMsg{X: 5, Y: lineOf(t, a, "n2"), Button: tea.MouseLeft})
	a, _ = send(a, cmd())
	if _, ok := a.overlay.(confirmDialog); !ok || a.home.selected != "n1" {
		t.Fatalf("overlay %v, selected %q", a.overlay, a.home.selected)
	}
}

func TestWheelOnEmptyTablesKeepsCursor(t *testing.T) {
	a := mouseApp(t, 120, 30)
	a.events = newEvents() // a fresh empty table has its cursor at 0
	a.events.resize(a.width, a.bodyHeight())
	for _, c := range []struct {
		tab int
		cur func() int
	}{
		{tabEventsLog, func() int { return a.events.table.Cursor() }},
		{tabBuildsList, func() int { return a.builds.table.Cursor() }},
	} {
		a.active = c.tab
		if c.cur() != 0 {
			t.Fatalf("tab %d: start cursor %d", c.tab, c.cur())
		}
		for _, b := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp} {
			a, _ = send(a, tea.MouseWheelMsg{X: 5, Y: 6, Button: b})
			if c.cur() != 0 {
				t.Fatalf("tab %d: cursor %d after %v", c.tab, c.cur(), b)
			}
		}
	}
}

func TestWheelScrollsBuildLogUpFromBottom(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1")
	a, _ = send(a, openBuildMsg{jobID: "j1", nodeID: "n1", state: "running"})
	b := a.buildTabs[0]
	for i := range 100 {
		b.lines = append(b.lines, fmt.Sprintf("line %d", i))
	}
	b.vp.SetContent(strings.Join(b.lines, "\n"))
	b.vp.GotoBottom()
	bottom := b.vp.YOffset()
	a, _ = send(a, tea.MouseWheelMsg{X: 5, Y: 10, Button: tea.MouseWheelUp})
	if got := a.buildTabs[0].vp.YOffset(); got != bottom-wheelStep {
		t.Fatalf("offset %d, want %d", got, bottom-wheelStep)
	}
}

func TestTabBarKeepsActiveBuildTabOnScreen(t *testing.T) {
	a := mouseApp(t, 80, 24, "n1")
	for i := range 4 {
		a, _ = send(a, openBuildMsg{jobID: fmt.Sprintf("job%d", i), nodeID: fmt.Sprintf("node%04d", i), state: "succeeded"})
	}
	x := func(s string) int {
		bar := strings.Split(plain(a), "\n")[0]
		i := strings.Index(bar, s)
		if i < 0 {
			t.Fatalf("%q not in the tab bar: %q", s, bar)
		}
		return lipgloss.Width(bar[:i])
	}
	x("‹")
	a = click(a, x("build node0003")+1, 0, tea.MouseLeft)
	if a.active != firstBuildTab+3 {
		t.Fatalf("a click on the active tab moved to %d", a.active)
	}
	a = click(a, x("build node0002")+1, 0, tea.MouseLeft)
	if a.active != firstBuildTab+2 {
		t.Fatalf("a click on node0002 moved to %d", a.active)
	}
	a = click(a, x("Events")+1, 0, tea.MouseLeft)
	if a.active != tabEventsLog {
		t.Fatalf("a click on Events moved to %d", a.active)
	}
}

func TestStatusBarKeepsHelpWithLongStatus(t *testing.T) {
	a := mouseApp(t, 80, 24, "n1")
	a.snap.FactorySyncError = strings.Repeat("connection refused ", 4)
	a.flash(strings.Repeat("push failed badly ", 4), true)
	lines := strings.Split(plain(a), "\n")
	if last := lines[len(lines)-1]; !strings.Contains(last, "? help") || !strings.HasPrefix(last, " push failed") {
		t.Fatalf("status line: %q", last)
	}
}

func TestWheelScrollsOpenPane(t *testing.T) {
	var kv []string
	for i := range 30 {
		kv = append(kv, fmt.Sprintf(`"k%02d":%d`, i, i))
	}
	ts := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	evs := []*monitorv1.Event{
		{Id: 1, Ts: ts, Type: "node.up", NodeId: "n1", Severity: "info", Message: "older"},
		{Id: 2, Ts: ts, Type: "node.up", NodeId: "n1", Severity: "info", Message: "newer", Data: "{" + strings.Join(kv, ",") + "}"},
	}
	a, _ := newInfoApp(t, &infoEnv{}, evs, "n1")
	a, _ = send(a, press("5"), press("enter")) // the detail's Events sub-tab, newest first
	if !a.home.detail.paneOpen {
		t.Fatal("detail pane did not open")
	}
	a, _ = send(a, tea.MouseWheelMsg{X: 60, Y: lineOf(t, a, `"k01"`), Button: tea.MouseWheelDown})
	if a.home.detail.pane.YOffset() != wheelStep || a.home.detail.table.Cursor() != 0 {
		t.Fatalf("detail: pane offset %d, cursor %d", a.home.detail.pane.YOffset(), a.home.detail.table.Cursor())
	}
	a, _ = send(a, press("esc"), press("esc"), press("E"), press("enter"))
	if !a.events.paneOpen {
		t.Fatal("events pane did not open")
	}
	a, _ = send(a, tea.MouseWheelMsg{X: 10, Y: lineOf(t, a, `"k01"`), Button: tea.MouseWheelDown})
	if a.events.pane.YOffset() != wheelStep || a.events.table.Cursor() != 0 {
		t.Fatalf("events: pane offset %d, cursor %d", a.events.pane.YOffset(), a.events.table.Cursor())
	}
	a, _ = send(a, tea.MouseWheelMsg{X: 10, Y: lineOf(t, a, `"k05"`), Button: tea.MouseWheelUp})
	if a.events.pane.YOffset() != 0 {
		t.Fatalf("events: pane offset %d after wheel up", a.events.pane.YOffset())
	}
}

var underline = regexp.MustCompile(`\x1b\[(?:[0-9]+;)*4(?:;[0-9]+)*m`)

func TestFocusedPaneTitleUnderlined(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1")
	if !underline.MatchString(a.home.listView()) || underline.MatchString(a.home.detailView()) {
		t.Fatal("list focused: only the list title should be underlined")
	}
	a, _ = send(a, press("enter"))
	if underline.MatchString(a.home.listView()) || !underline.MatchString(a.home.detailView()) {
		t.Fatal("detail focused: only the detail title should be underlined")
	}
}

func TestMutedTextIsFaint(t *testing.T) {
	a := mouseApp(t, 120, 30, "n1")
	bar := a.tabBar()
	if strings.Contains(bar, ";90m") || strings.Contains(bar, "[90m") || !strings.Contains(bar, "\x1b[2m") {
		t.Fatalf("inactive tabs are not faint: %q", bar)
	}
}
