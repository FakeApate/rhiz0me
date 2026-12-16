// Package tui is the Bubble Tea front end of the operator. The root model owns the
// workspace tabs and at most one overlay; fleet state lives in console.Core and the
// TUI keeps only view state and staged edits.
package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/console"
)

// Deps are the services the TUI drives.
type Deps struct {
	Core    *console.Core
	Monitor *client.MonitorClient
	Factory *client.Client
}

// Run starts the core and the program and returns when the user quits or ctx ends.
func Run(ctx context.Context, d Deps) error {
	go d.Core.Run(ctx)
	p := tea.NewProgram(newApp(d), tea.WithContext(ctx))
	if _, err := p.Run(); err != nil && !errors.Is(err, tea.ErrProgramKilled) {
		return err
	}
	return nil
}

const flashDuration = 5 * time.Second

const closeHint = "press esc again to close"

// updateMsg says the core's state changed.
type updateMsg struct{}

// tickMsg re-renders relative ages once a second.
type tickMsg time.Time

// clearFlashMsg clears the flash it was issued for, and no later one.
type clearFlashMsg struct{ seq int }

type app struct {
	deps      Deps
	active    int // index into tabs()
	home      homeModel
	events    eventsModel
	builds    buildsModel
	buildTabs []*buildModel
	buildGen  int               // the last watch generation handed to a build tab
	fetching  map[fetchKey]bool // live fetches in flight
	overlay   overlay
	snap      console.Snapshot
	keys      keyMap
	width     int
	height    int
	flashText string
	flashErr  bool
	flashSeq  int
	closing   bool // closeHint is on screen: the next Back key quits
}

func newApp(d Deps) app {
	a := app{deps: d, snap: d.Core.Snapshot(), home: newHome(), events: newEvents(), builds: newBuilds(), fetching: map[fetchKey]bool{}, keys: newKeyMap()}
	a.home.detail.invFn = d.Core.InventoryFor
	a.home.setSnapshot(a.snap)
	a.events.setEvents(a.snap.Events)
	return a
}

func (a app) Init() tea.Cmd { return tea.Batch(waitForUpdate(a.deps.Core), tick()) }

// waitForUpdate blocks on the core's update signal; it is re-issued after each one.
func waitForUpdate(core *console.Core) tea.Cmd {
	return func() tea.Msg {
		<-core.Updates()
		return updateMsg{}
	}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// flash shows msg in the status bar for flashDuration.
func (a *app) flash(msg string, isErr bool) tea.Cmd {
	a.flashSeq++
	a.flashText, a.flashErr = msg, isErr
	a.closing = false
	seq := a.flashSeq
	return tea.Tick(flashDuration, func(time.Time) tea.Msg { return clearFlashMsg{seq: seq} })
}

func (a app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		h := a.bodyHeight()
		a.home.resize(msg.Width, h)
		a.events.resize(msg.Width, h)
		a.builds.resize(msg.Width, h)
		for _, b := range a.buildTabs {
			b.resize(msg.Width, h)
		}
	case updateMsg:
		a.snap = a.deps.Core.Snapshot()
		cmd = tea.Batch(a.applySnapshot(), waitForUpdate(a.deps.Core))
	case tickMsg:
		cmd = tea.Batch(a.applySnapshot(), tick())
	case flashMsg:
		cmd = a.flash(msg.text, msg.isErr)
	case openConfirmMsg:
		a = a.withOverlay(confirmDialog{question: msg.question, onYes: msg.onYes})
	case confirmYesMsg:
		a.overlay = nil
		cmd = msg.onYes
	case openFormMsg:
		a = a.withOverlay(msg.form)
	case selectRowMsg:
		a.home.detail.stage = nil
		cmd = a.selectRow(msg.row)
	case tea.MouseMsg:
		cmd = a.handleMouse(msg)
	case replayKeyMsg:
		a.home.detail.stage = nil
		cmd = a.handleKey(msg.key)
	case fetchRequestMsg:
		cmd = a.startFetch(fetchKey(msg))
	case fetchDoneMsg:
		delete(a.fetching, msg.fetchKey)
		a.snap = a.deps.Core.Snapshot() // the fetch stored live sysinfo
		cmd = a.applySnapshot()
		if msg.err != nil && msg.tab != tabInventory { // the Inventory tab shows its own error
			cmd = tea.Batch(cmd, a.flash("fetch failed: "+msg.err.Error(), true))
		}
	case openNodeMsg:
		cmd = a.openNode(msg)
	case openBuildMsg:
		cmd = a.openBuildTab(msg)
	case watchStartedMsg:
		if _, b := a.buildTab(msg.jobID); b != nil {
			cmd = b.handle(msg)
		} else if msg.cancel != nil { // the tab closed before the watch started
			msg.cancel()
		}
	case jobEventMsg:
		if _, b := a.buildTab(msg.jobID); b != nil {
			cmd = b.handle(msg)
		}
	case buildsLoadedMsg:
		a.builds.loading = false
		a.builds.err = ""
		if msg.err != nil {
			a.builds.err = msg.err.Error()
		} else {
			a.builds.set(msg.builds)
		}
	case pushRequestMsg:
		cmd = pushCmd(a.deps.Core, msg.id, msg.cfg)
	case pushDoneMsg:
		cmd = a.pushDone(msg)
	case clearFlashMsg:
		if msg.seq == a.flashSeq {
			a.flashText, a.closing = "", false
		}
	case closeOverlayMsg:
		a.overlay = nil
		a.home.detail.dropEmptyStage() // a cancelled form leaves an empty stage
		a.home.detail.refresh()        // a form may have staged an edit
	case tea.KeyPressMsg:
		cmd = a.handleKey(msg)
	case spinner.TickMsg:
		// Each spinner rejects ticks that are not its own, so all get every tick, and an
		// overlay or another tab never stalls them.
		cmds := []tea.Cmd{a.home.handle(msg)}
		for _, b := range a.buildTabs {
			cmds = append(cmds, b.handle(msg))
		}
		cmd = tea.Batch(cmds...)
	default:
		// Non-key messages (fetch results, cursor blink) go to the overlay when one is
		// open, else to the active tab.
		switch {
		case a.overlay != nil:
			cmd = a.updateOverlay(msg)
		case a.active == tabDashboard:
			cmd = a.home.handle(msg)
		case a.active == tabEventsLog:
			cmd = a.events.handle(msg)
		}
	}
	a.syncFocus()
	a.updateActionKeys()
	if c := a.autoFetch(); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	was := a.home.detail.refreshing
	a.home.detail.refreshing = a.fetching[fetchKey{a.home.selected, a.home.detail.tab}]
	if a.home.detail.refreshing && !was { // the tick chain stops while not refreshing
		cmd = tea.Batch(cmd, a.home.detail.spin.Tick)
	}
	return a, cmd
}

// startFetch starts a live fetch unless the same one is already running.
func (a *app) startFetch(k fetchKey) tea.Cmd {
	if a.fetching[k] {
		return nil
	}
	a.fetching[k] = true
	return fetchCmd(a.deps.Core, k)
}

// autoFetch fetches the inventory once when the Inventory tab opens for a node the
// core has not tried yet; a failed attempt counts, so it never loops.
func (a *app) autoFetch() tea.Cmd {
	id := a.home.focusID()
	if a.active != tabDashboard || id == "" || a.home.detail.tab != tabInventory || a.home.node() == nil {
		return nil
	}
	if _, ok := a.deps.Core.InventoryFor(id); ok {
		return nil
	}
	return a.startFetch(fetchKey{id, tabInventory})
}

// openNode focuses the Dashboard with the node selected, asking first when the node on screen has
// staged edits.
func (a *app) openNode(m openNodeMsg) tea.Cmd {
	if !slices.ContainsFunc(a.snap.Nodes, func(n console.NodeView) bool { return n.ID == m.id }) {
		return a.flash("node "+m.id+" is not in the fleet", true)
	}
	if n := a.home.detail.stagedCount(); n > 0 && !m.force && m.id != a.home.selected {
		return confirm(fmt.Sprintf("discard %d unsent changes?", n), func() tea.Msg { return openNodeMsg{id: m.id, force: true} })
	}
	if m.force {
		a.home.detail.stage = nil
	}
	a.home.selectNode(m.id)
	a.active = tabDashboard
	return nil
}

// quit asks first when edits are staged, even over an overlay; over the ask itself it
// quits, and without staged edits it always quits.
func (a *app) quit() tea.Cmd {
	_, asking := a.overlay.(confirmDialog)
	if n := a.home.detail.stagedCount(); n > 0 && !asking {
		return confirm(fmt.Sprintf("discard %d unsent changes?", n), tea.Quit)
	}
	return tea.Quit
}

// canGoBack is whether the Back key has something to close or leave on the active tab.
func (a app) canGoBack() bool {
	switch a.active {
	case tabDashboard:
		h := a.home
		return h.detail.paneOpen || h.focus == paneDetail || h.filter.Value() != ""
	case tabEventsLog:
		return a.events.paneOpen || a.events.filter.Value() != ""
	case tabBuildsList:
		return false
	}
	return true // a build tab closes
}

func (a *app) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	closing := a.closing
	if closing { // any key takes the hint away
		a.flashText, a.closing = "", false
	}
	switch {
	case key.Matches(msg, a.keys.Quit):
		return a.quit()
	case a.overlay != nil:
		return a.updateOverlay(msg)
	case a.tabs()[a.active].typing():
		if a.active == tabEventsLog {
			return a.events.update(msg, a.keys)
		}
		return a.home.update(msg, a.keys)
	case key.Matches(msg, a.keys.Back) && !a.canGoBack():
		if closing {
			return a.quit()
		}
		cmd := a.flash(closeHint, false)
		a.closing = true
		return cmd
	case key.Matches(msg, a.keys.Help):
		*a = a.withOverlay(newHelpOverlay(a.keys, a.height))
		return nil
	case key.Matches(msg, a.keys.CloseTab):
		return a.closeTab(a.active)
	case key.Matches(msg, a.keys.NextTab):
		a.cycleTab(1)
		return nil
	case key.Matches(msg, a.keys.PrevTab):
		a.cycleTab(-1)
		return nil
	case key.Matches(msg, a.keys.Events):
		a.active = tabEventsLog
		return nil
	case key.Matches(msg, a.keys.Builds):
		return a.openBuilds()
	case key.Matches(msg, a.keys.Mint):
		return a.openMint()
	case a.active == tabEventsLog:
		return a.events.update(msg, a.keys)
	case a.active == tabBuildsList:
		return a.builds.update(msg, a.keys, a.deps.Monitor)
	case a.active >= firstBuildTab:
		if key.Matches(msg, a.keys.Back) {
			return a.closeTab(a.active)
		}
		return a.buildTabs[a.active-firstBuildTab].update(msg, a.keys)
	case msg.String() == "d" || msg.String() == "c" || msg.String() == "R":
		return a.actionKey(msg)
	}
	return a.home.update(msg, a.keys)
}

// applySnapshot feeds a.snap to the home screen and flashes its notice.
func (a *app) applySnapshot() tea.Cmd {
	a.events.setEvents(a.snap.Events)
	notice, gone := a.home.setSnapshot(a.snap)
	if gone {
		// A form or dialog opened for the removed node would write into a dead stage.
		switch a.overlay.(type) {
		case *configForm, confirmDialog, *downloadDialog, *revokeDialog:
			a.overlay = nil
		}
	}
	if notice != "" {
		return a.flash(notice, true)
	}
	return nil
}

// pushDone keeps the stage and shows the error on failure; on success the stage is
// replaced by a fresh one over the refreshed node.
func (a *app) pushDone(msg pushDoneMsg) tea.Cmd {
	a.home.detail.pushing = false
	if msg.err != nil {
		return a.flash("push failed: "+msg.err.Error(), true)
	}
	if a.home.selected == msg.id {
		a.home.detail.stage = nil
	}
	a.snap = a.deps.Core.Snapshot()
	note := "pushed"
	if msg.pending {
		note = "saved, node offline"
	}
	return tea.Batch(a.applySnapshot(), a.flash(note, false))
}

func (a *app) updateOverlay(msg tea.Msg) tea.Cmd {
	m, cmd := a.overlay.Update(msg)
	o, ok := m.(overlay)
	if !ok {
		o = nil // an overlay that returns another model closes
	}
	a.overlay = o
	return cmd
}

// syncFocus points the core's focused-node refresh at the detail on screen.
func (a app) syncFocus() {
	id := ""
	if a.active == tabDashboard {
		id = a.home.focusID()
	}
	if a.deps.Core.Focused() != id {
		a.deps.Core.Focus(id)
	}
}

func (a app) View() tea.View {
	var body string
	switch {
	case a.active == tabEventsLog:
		body = a.events.view()
	case a.active == tabBuildsList:
		body = a.builds.view()
	case a.active >= firstBuildTab:
		body = a.buildTabs[a.active-firstBuildTab].view()
	default:
		body = a.home.view()
	}
	s := a.tabBar() + "\n" + body + "\n" + a.statusBar()
	if a.overlay != nil {
		s = renderOverlay(s, a.width, a.height, frameDialog(a.overlay))
	}
	// Cut to the terminal so a tiny window never wraps or scrolls.
	v := tea.NewView(lipgloss.NewStyle().MaxWidth(max(a.width, 1)).MaxHeight(max(a.height, 1)).Render(s))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}
