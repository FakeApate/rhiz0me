package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fakeapate/rhiz0me/operator/console"
)

// sideBySideMinWidth is the narrowest terminal that shows the list and the detail
// together; below it the detail replaces the list.
const sideBySideMinWidth = 100

// listPaneWidth fits the list columns, their cell padding and the pane border.
const listPaneWidth = 45

var (
	listColumns = []table.Column{
		{Title: "", Width: 1},
		{Title: "ID", Width: 8},
		{Title: "LIFECYCLE", Width: 9},
		{Title: "RTT", Width: 7},
		{Title: "CHECKED", Width: 8},
	}
)

// pane is which dashboard pane has the keys.
type pane int

const (
	paneList pane = iota
	paneDetail
)

// homeModel is the home screen: the node list and the selected node's detail.
type homeModel struct {
	snap      console.Snapshot
	nodes     []console.NodeView // sorted and filtered, one per list row
	selected  string
	list      table.Model
	filter    textinput.Model
	filtering bool
	focus     pane // below sideBySideMinWidth the detail pane also replaces the list
	detail    detailModel
	width     int
	height    int
}

func newHome() homeModel {
	f := textinput.New()
	f.Prompt = "/"
	h := homeModel{
		list:   table.New(table.WithColumns(listColumns), table.WithKeyMap(tableKeys())),
		filter: f,
		detail: newDetail(),
	}
	h.setFocus(paneList)
	return h
}

// setFocus gives the keys to p and lights only its table's selected row.
func (h *homeModel) setFocus(p pane) {
	h.focus = p
	h.paintRows(h.list.Cursor())
	for _, t := range []struct {
		m  *table.Model
		on bool
	}{{&h.list, p == paneList}, {&h.detail.table, p == paneDetail}} {
		if t.on {
			t.m.Focus()
		} else {
			t.m.Blur()
		}
		t.m.SetStyles(tableStyles(t.on))
	}
}

func (h homeModel) wide() bool { return h.width >= sideBySideMinWidth }

// focusID is the node the core should keep fresh: the one whose detail is on screen.
func (h homeModel) focusID() string {
	if h.wide() || h.focus == paneDetail {
		return h.selected
	}
	return ""
}

// setSnapshot applies fleet state. When the selected node left the roster it closes
// the detail, and when that drops staged edits it returns a notice for the status bar.
func (h *homeModel) setSnapshot(snap console.Snapshot) (notice string, gone bool) {
	was := h.selected
	h.snap = snap
	if gone = was != "" && h.node() == nil; gone {
		h.setFocus(paneList)
		if h.detail.stage != nil && h.detail.stage.count() > 0 {
			notice = fmt.Sprintf("node %s removed, staged edits dropped", was)
		}
	}
	h.applyFilter()
	return notice, gone
}

// applyFilter rebuilds the list rows and keeps the cursor on the selected node.
func (h *homeModel) applyFilter() {
	ns := sortNodes(h.snap.Nodes)
	if q := h.filter.Value(); q != "" {
		ns = filterNodes(ns, q)
	}
	h.nodes = ns
	cursor := 0
	for i, n := range ns {
		if n.ID == h.selected {
			cursor = i
		}
	}
	h.paintRows(cursor)
	h.list.SetCursor(cursor)
	h.syncSelected()
}

// paintRows sets the list rows. The selected row of the focused list re-opens the
// selection style after the dot, whose colour reset would otherwise end it.
func (h *homeModel) paintRows(cursor int) {
	now := time.Now()
	sel := tableStyles(true).Selected.Render("x")
	open := sel[:strings.Index(sel, "x")]
	rows := make([]table.Row, len(h.nodes))
	for i, n := range h.nodes {
		rows[i] = styleRow(n, nodeRowAt(n, now))
		if i == cursor && h.focus == paneList && n.Lifecycle != lifecycleRevoked {
			rows[i][0] += open
		}
	}
	h.list.SetRows(rows)
}

// syncSelected reads the selection from the list cursor and points the detail at it.
func (h *homeModel) syncSelected() {
	h.selected = ""
	if c := h.list.Cursor(); c >= 0 && c < len(h.nodes) {
		h.selected = h.nodes[c].ID
	}
	h.paintRows(h.list.Cursor())
	h.detail.setNode(h.node(), h.snap.Events)
}

// node is the selected node from the snapshot, nil when none.
func (h homeModel) node() *console.NodeView {
	for i := range h.snap.Nodes {
		if h.snap.Nodes[i].ID == h.selected {
			return &h.snap.Nodes[i]
		}
	}
	return nil
}

// styleRow colors the status dot only: a table wraps the whole row in the selected
// style, and a coloured cell would reset it. Revoked rows go faint throughout.
func styleRow(n console.NodeView, cells []string) table.Row {
	if n.Lifecycle == lifecycleRevoked {
		for i := range cells {
			cells[i] = faintStyle.Render(cells[i])
		}
		return cells
	}
	st := faintStyle
	switch n.Reachability {
	case "unreachable":
		st = errStyle
	case "reachable":
		st = okStyle
	}
	cells[0] = st.Render(cells[0])
	return cells
}

func (h *homeModel) resize(w, ht int) {
	h.width, h.height = w, ht
	listW, detailW := w, w
	if h.wide() {
		listW, detailW = listPaneWidth, w-listPaneWidth
	}
	h.list.SetWidth(max(listW-2, 1))
	h.list.SetHeight(max(ht-3, 1)) // border and title line
	h.detail.setSize(max(detailW-2, 1), max(ht-2, 1))
}

func (h *homeModel) update(msg tea.KeyPressMsg, k keyMap) tea.Cmd {
	if h.filtering {
		switch {
		case msg.String() == "esc": // not Back: q must stay typeable
			h.filter.Reset()
		case key.Matches(msg, k.Open):
		default:
			var cmd tea.Cmd
			h.filter, cmd = h.filter.Update(msg)
			h.applyFilter()
			return cmd
		}
		h.filtering = false
		h.filter.Blur()
		h.applyFilter()
		return nil
	}
	var cmd tea.Cmd
	switch {
	case key.Matches(msg, k.NextSub):
		h.detail.setTab((h.detail.tab + 1) % tabCount)
	case key.Matches(msg, k.PrevSub):
		h.detail.setTab((h.detail.tab + tabCount - 1) % tabCount)
	case key.Matches(msg, k.JumpTab):
		h.detail.setTab(tab(msg.String()[0] - '1'))
	case key.Matches(msg, k.Back):
		if h.detail.paneOpen {
			h.detail.paneOpen = false
			h.detail.refresh()
		} else if h.focus == paneDetail {
			h.setFocus(paneList)
		} else if h.filter.Value() != "" {
			h.filter.Reset()
			h.applyFilter()
		}
	case key.Matches(msg, k.FocusLeft) && h.focus == paneDetail:
		h.setFocus(paneList)
	case key.Matches(msg, k.FocusLeft): // the list is the leftmost pane
	case h.focus == paneDetail:
		var handled bool
		if cmd, handled = h.detail.infoKey(msg); handled {
			break
		}
		if cmd, handled = h.detailKey(msg); !handled {
			if h.detail.paneOpen {
				h.detail.pane, cmd = h.detail.pane.Update(msg)
			} else {
				h.detail.table, cmd = h.detail.table.Update(msg)
			}
		}
	case key.Matches(msg, k.Open), key.Matches(msg, k.FocusRight):
		if h.selected != "" {
			h.setFocus(paneDetail)
		}
	case key.Matches(msg, k.Filter):
		if n := h.detail.stagedCount(); n > 0 { // filtering can move the selection
			return confirm(fmt.Sprintf("discard %d unsent changes?", n), func() tea.Msg { return replayKeyMsg{key: msg} })
		}
		h.filtering = true
		cmd = h.filter.Focus()
	default:
		next, c := h.list.Update(msg)
		if n := h.detail.stagedCount(); n > 0 && h.cursorID(next) != h.selected {
			question := fmt.Sprintf("discard %d unsent changes?", n)
			return confirm(question, func() tea.Msg { return replayKeyMsg{key: msg} })
		}
		h.list, cmd = next, c
		h.syncSelected()
	}
	return cmd
}

// cursorID is the id of the node under t's cursor, "" when none.
func (h homeModel) cursorID(t table.Model) string {
	if c := t.Cursor(); c >= 0 && c < len(h.nodes) {
		return h.nodes[c].ID
	}
	return ""
}

// handle passes a non-key message to the filter input (cursor blink) and the spinner.
func (h *homeModel) handle(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	h.filter, cmd = h.filter.Update(msg)
	if h.detail.refreshing {
		var c tea.Cmd
		h.detail.spin, c = h.detail.spin.Update(msg)
		cmd = tea.Batch(cmd, c)
	}
	return cmd
}

// selectNode clears the filter, selects node id and opens its detail; false when the
// node is not in the roster.
func (h *homeModel) selectNode(id string) bool {
	h.filter.Reset()
	h.filtering = false
	h.filter.Blur()
	h.selected = id
	h.applyFilter()
	if h.selected != id {
		return false
	}
	h.setFocus(paneDetail)
	return true
}

func (h homeModel) view() string {
	switch {
	case h.wide():
		return lipgloss.JoinHorizontal(lipgloss.Top, h.listView(), h.detailView())
	case h.focus == paneDetail:
		return h.detailView()
	}
	return h.listView()
}

func (h homeModel) listView() string {
	w := listPaneWidth
	if !h.wide() {
		w = h.width
	}
	title := "Nodes"
	if !h.snap.Connected && h.snap.LastError != "" {
		title += " (stale)"
	}
	focused := h.focus == paneList
	head := titleStyle.Render(title)
	if focused {
		head = focusStyle.Render(title)
	}
	if h.filtering || h.filter.Value() != "" {
		head += "  " + h.filter.View()
	}
	body := h.list.View()
	if len(h.snap.Nodes) == 0 {
		body = faintStyle.Render("no nodes yet, press m to mint one")
	}
	return framePane(w, h.height, focused, head+"\n"+body)
}

func (h homeModel) detailView() string {
	w := h.width
	if h.wide() {
		w -= listPaneWidth
	}
	return framePane(w, h.height, h.focus == paneDetail, h.detail.view(h.focus == paneDetail))
}

// framePane boxes content in a w by h border, cutting lines that do not fit instead of
// wrapping them.
func framePane(w, h int, focused bool, content string) string {
	return paneBorder(focused).Width(w).Height(h).Render(lipgloss.NewStyle().MaxWidth(max(w-2, 1)).Render(content))
}

type tab int

const (
	tabPorts tab = iota
	tabInventory
	tabSysinfo
	tabHealth
	tabEvents
	tabCount
)

var tabNames = [...]string{"Ports", "Inventory", "Sysinfo", "Health", "Events"}

func (t tab) String() string { return tabNames[t] }

// detailModel is the selected node's header, tab bar and the active tab's body.
// Ports, Inventory and Events render through one table; Sysinfo and Health are text.
type detailModel struct {
	tab     tab
	node    *console.NodeView
	events  []console.EventView
	table   table.Model
	rows    []configRow // the Ports or Inventory rows behind the table
	stage   *staged     // unsent edits to node, nil when none
	pushing bool        // a push is in flight; edits are refused
	width   int
	height  int

	evRows     []console.EventView // the Events rows behind the table, newest first
	hostFn     func(id string) (console.HostSourcesView, bool)
	host       console.HostSourcesView // cached inventory contents of node
	hostOK     bool                    // a fetch was attempted
	refreshing bool                    // a host fetch for node is in flight
	spin       spinner.Model
	pane       viewport.Model // bottom pane: a file's contents or an event's data
	paneOpen   bool
	paneKey    string // the path or event id shown in the pane
}

func newDetail() detailModel {
	return detailModel{
		table: table.New(table.WithKeyMap(tableKeys())),
		spin:  spinner.New(spinner.WithSpinner(spinner.Dot)),
		pane:  newPane(),
	}
}

func (d *detailModel) setNode(n *console.NodeView, events []console.EventView) {
	if n == nil || d.node == nil || n.ID != d.node.ID {
		d.table.SetCursor(0)
		d.stage = nil // staged edits belong to one node
		d.paneOpen = false
	}
	d.node, d.events = n, events
	d.refresh()
}

func (d *detailModel) setTab(t tab) {
	if t < 0 || t >= tabCount {
		return
	}
	if t != d.tab {
		d.tab = t
		d.table.SetCursor(0)
		d.paneOpen = false
	}
	d.refresh()
}

func (d *detailModel) setSize(w, h int) {
	d.width, d.height = w, h
	d.table.SetWidth(w)
	d.refresh()
}

// refresh sets the table's columns and rows for the active tab.
func (d *detailModel) refresh() {
	if d.node == nil {
		d.table.SetRows(nil)
		return
	}
	n := *d.node
	var cols []table.Column
	var rows []table.Row
	d.rows = nil
	h := d.height - 2 // header and tab bar
	if d.tab <= tabInventory {
		h-- // key hint
		if n.ConfigError != "" {
			h--
		}
	}
	d.pane.SetWidth(max(d.width, 1))
	d.hostOK = false
	if d.hostFn != nil {
		d.host, d.hostOK = d.hostFn(n.ID)
	}
	d.evRows = nil
	st := d.stage
	if st == nil {
		st = newStaged(n)
	}
	switch d.tab {
	case tabPorts:
		cols = fitColumns(d.width, []table.Column{{Title: "PORT", Width: 6}, {Title: "TARGET"}, {Title: "STATE", Width: 14}})
		d.rows = st.portRows(n)
		for _, r := range d.rows {
			rows = append(rows, table.Row{r.Key, r.Value, string(r.State)})
		}
	case tabInventory:
		cols = fitColumns(d.width, []table.Column{{Title: "PATH"}, {Title: "STATE", Width: 14}})
		d.rows = st.inventoryRows(n)
		for _, r := range d.rows {
			rows = append(rows, table.Row{r.Key, string(r.State)})
		}
	case tabEvents:
		cols = fitColumns(d.width, []table.Column{{Title: "WHEN", Width: 8}, {Title: "SEVERITY", Width: 8}, {Title: "TYPE", Width: 16}, {Title: "MESSAGE"}})
		now := time.Now()
		for i := len(d.events) - 1; i >= 0; i-- {
			if e := d.events[i]; e.NodeID == n.ID {
				rows = append(rows, table.Row{age(e.Ts, now), e.Severity, e.Type, e.Message})
				d.evRows = append(d.evRows, e)
			}
		}
	default:
		d.table.SetRows(nil)
		return
	}
	defer d.fillPane()
	if d.paneOpen {
		var ph int
		h, ph = splitPane(h, len(rows))
		d.pane.SetHeight(ph)
	}
	d.table.SetHeight(max(h, 1))
	d.table.SetColumns(cols)
	d.table.SetRows(rows)
	// An empty table parks the cursor at -1; an open pane shrinks the table, and only
	// SetCursor scrolls the selected row back into view.
	if len(rows) > 0 && (d.table.Cursor() < 0 || d.paneOpen) {
		d.table.SetCursor(max(d.table.Cursor(), 0))
	}
}

// fitColumns gives the one zero-width column whatever width the others and the cell
// padding leave.
func fitColumns(w int, cols []table.Column) []table.Column {
	rest := w
	for _, c := range cols {
		rest -= c.Width + 2
	}
	for i := range cols {
		if cols[i].Width == 0 {
			cols[i].Width = max(rest, 1)
		}
	}
	return cols
}

func (d detailModel) view(focused bool) string {
	if d.node == nil {
		return faintStyle.Render("no node selected")
	}
	n := *d.node
	title := titleStyle
	if focused {
		title = focusStyle
	}
	head := title.Render(shortID(n.ID)) + "  " + n.Reachability
	if n.Reachability == "reachable" {
		head += fmt.Sprintf("  %d ms", n.RTTMs)
	}
	if n.Reachability == "unknown" {
		head += "  " + faintStyle.Render("waiting for first probe")
	}
	bar := ""
	for t := range tabCount {
		name := t.String()
		if t == d.tab {
			name = titleStyle.Render("[" + name + "]")
		} else {
			name = " " + name + " "
		}
		bar += name + " "
	}
	if c := d.stagedCount(); c > 0 {
		head += "  " + fmt.Sprintf("%d unsent", c)
	}
	if d.pushing {
		head += "  pushing"
	}
	body := d.body(n)
	if d.tab <= tabInventory && n.ConfigError != "" {
		body = errStyle.Render(n.ConfigError) + "\n" + body
	}
	return head + "\n" + bar + "\n" + body
}

func (d *detailModel) ensureStage() *staged {
	if d.stage == nil {
		d.stage = newStaged(*d.node)
	}
	return d.stage
}

// dropEmptyStage forgets a stage without edits so its frozen base never outlives the
// live config.
func (d *detailModel) dropEmptyStage() {
	if d.stage != nil && d.stage.count() == 0 {
		d.stage = nil
	}
}

func (d detailModel) stagedCount() int {
	if d.stage == nil {
		return 0
	}
	return d.stage.count()
}

// selectedRow is the Ports or Inventory row under the table cursor.
func (d detailModel) selectedRow() (configRow, bool) {
	c := d.table.Cursor()
	if c < 0 || c >= len(d.rows) {
		return configRow{}, false
	}
	return d.rows[c], true
}

func (d detailModel) body(n console.NodeView) string {
	switch d.tab {
	case tabSysinfo:
		s := n.SysInfo
		if !s.Present {
			return faintStyle.Render("no sysinfo reported yet, r to fetch") + d.fetchStatus()
		}
		out := fmt.Sprintf("uptime  %s\nload    %.2f %.2f %.2f\nmemory  %.0f%% used\nuser    %s",
			time.Duration(s.UptimeS)*time.Second, s.Load1, s.Load5, s.Load15, s.MemUsedPct, s.User)
		return out + d.fetchStatus()
	case tabHealth:
		rtt := "-"
		if n.Reachability == "reachable" {
			rtt = fmt.Sprintf("%d ms", n.RTTMs)
		}
		return fmt.Sprintf("reachability  %s\nrtt           %s\nlast checked  %s",
			n.Reachability, rtt, age(n.LastChecked, time.Now()))
	}
	t := d.table.View()
	if d.tab <= tabInventory {
		hint := "a add  e edit  x remove  u undo  U undo all  p push"
		if d.tab == tabInventory {
			hint = "a add  x remove  u undo  U undo all  p push"
			if len(d.rows) == 0 {
				t = faintStyle.Render("no files configured: add a path, then push")
			}
		}
		t += "\n" + faintStyle.Render(hint)
	}
	if d.paneOpen {
		return t + "\n" + faintStyle.Render(d.paneTitle()+" (esc closes)") + "\n" + d.pane.View()
	}
	return t
}
