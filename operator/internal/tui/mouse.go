package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// wheelStep is how many rows one wheel notch scrolls.
const wheelStep = 3

// selectRowMsg re-runs a list click or wheel move after the staged edits were discarded.
type selectRowMsg struct{ row int }

// layout is the geometry the hit tests share: the tab bar height, the list pane width
// and whether the list and detail sit side by side.
func (a app) layout() (tabBarH, listW int, wide bool) {
	return tabBarHeight, listPaneWidth, a.width >= sideBySideMinWidth
}

func (a *app) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if a.overlay != nil {
		if _, ok := msg.(tea.MouseClickMsg); ok {
			return a.updateOverlay(msg)
		}
		return nil
	}
	switch m := msg.(type) {
	case tea.MouseClickMsg:
		return a.click(m.X, m.Y, m.Button)
	case tea.MouseWheelMsg:
		switch m.Button {
		case tea.MouseWheelUp:
			return a.wheel(m.X, m.Y, -wheelStep)
		case tea.MouseWheelDown:
			return a.wheel(m.X, m.Y, wheelStep)
		}
	}
	return nil // releases and motion
}

func (a *app) click(x, y int, btn tea.MouseButton) tea.Cmd {
	barH, listW, wide := a.layout()
	if y < barH {
		left := 0
		for _, c := range a.tabCells() {
			left += c.w
			if x >= left {
				continue
			}
			switch {
			case c.i < 0: // the skipped-tabs marker
			case btn == tea.MouseLeft:
				a.active = c.i
			case btn == tea.MouseMiddle:
				return a.closeTab(c.i)
			}
			return nil
		}
		return nil
	}
	if btn != tea.MouseLeft {
		return nil
	}
	switch {
	case a.active == tabEventsLog:
		if r, ok := tableRow(a.events.table, y-barH-2); ok {
			a.events.table.SetCursor(r)
		}
	case a.active == tabBuildsList:
		if r, ok := tableRow(a.builds.table, y-barH-2); ok {
			a.builds.table.SetCursor(r)
		}
	case a.active == tabDashboard:
		h := &a.home
		if h.inList(x, listW, wide) {
			if r, ok := tableRow(h.list, y-barH-2); ok {
				return a.selectRow(r)
			}
		} else if h.selected != "" {
			h.setFocus(paneDetail)
			if y == barH+subTabLine {
				left := 1 // the pane border
				if wide {
					left += listW
				}
				if t, ok := subTabAt(x - left); ok {
					h.detail.setTab(t)
				}
				return nil
			}
			if r, ok := tableRow(h.detail.table, y-barH-h.detail.tableTop()); ok {
				h.detail.table.SetCursor(r)
			}
		}
	}
	return nil
}

// wheel scrolls the pane under the pointer by d rows; the list moves its cursor so the
// detail follows, through the same staged-edit ask as the keys.
func (a *app) wheel(x, y, d int) tea.Cmd {
	barH, listW, wide := a.layout()
	if y < barH {
		return nil
	}
	e, dt := &a.events, &a.home.detail
	switch {
	case a.active == tabEventsLog && e.paneOpen && y >= barH+3+lipgloss.Height(e.table.View()):
		scroll(&e.pane, d) // border, title line, table and the pane's title line above it
	case a.active == tabEventsLog:
		if len(e.table.Rows()) > 0 { // an empty table would park the cursor at -1
			e.table.MoveDown(d) // a negative d moves up
		}
	case a.active == tabBuildsList:
		if len(a.builds.table.Rows()) > 0 {
			a.builds.table.MoveDown(d)
		}
	case a.active >= firstBuildTab:
		scroll(&a.buildTabs[a.active-firstBuildTab].vp, d)
	case a.active == tabDashboard && a.home.inList(x, listW, wide):
		return a.selectRow(a.home.list.Cursor() + d)
	case a.active == tabDashboard && dt.paneOpen && y >= barH+dt.paneTop():
		scroll(&dt.pane, d)
	case a.active == tabDashboard && len(dt.table.Rows()) > 0:
		dt.table.MoveDown(d)
	}
	return nil
}

// scroll moves vp by d lines; ScrollDown ignores a negative d at the bottom.
func scroll(vp *viewport.Model, d int) {
	if d < 0 {
		vp.ScrollUp(-d)
	} else {
		vp.ScrollDown(d)
	}
}

// selectRow moves the list cursor to row. Leaving a node with staged edits asks first.
func (a *app) selectRow(row int) tea.Cmd {
	h := &a.home
	if len(h.nodes) == 0 {
		return nil
	}
	row = max(min(row, len(h.nodes)-1), 0)
	if n := h.detail.stagedCount(); n > 0 && h.nodes[row].ID != h.selected {
		return confirm(fmt.Sprintf("discard %d unsent changes?", n), func() tea.Msg { return selectRowMsg{row: row} })
	}
	h.setFocus(paneList)
	h.list.SetCursor(row)
	h.syncSelected()
	return nil
}

// inList is whether x is over the list pane; below the side-by-side width only the
// focused pane is on screen.
func (h homeModel) inList(x, listW int, wide bool) bool {
	if wide {
		return x < listW
	}
	return h.focus == paneList
}

// subTabLine is the detail's sub-tab bar below the tab bar: border and node line above it.
const subTabLine = 2

// subTabAt maps x, counted from the start of the sub-tab bar, to the tab drawn there. Each
// label has one cell on either side, then a gap.
func subTabAt(x int) (tab, bool) {
	left := 0
	for t := range tabCount {
		w := lipgloss.Width(t.String()) + 2
		if x >= left && x < left+w {
			return t, true
		}
		left += w + 1
	}
	return 0, false
}

// tableTop is the detail table's header line below the tab bar: border, node line and
// sub-tab line above it, plus the config error line.
func (d detailModel) tableTop() int {
	top := 3
	if d.tab == tabPorts && d.node != nil && d.node.ConfigError != "" {
		top++
	}
	return top
}

// paneTop is the open sub-pane's first line below the tab bar: the table, the key hint
// on Ports, and the pane's title line sit above it.
func (d detailModel) paneTop() int {
	top := d.tableTop() + lipgloss.Height(d.table.View()) + 1
	if d.tab == tabPorts {
		top++
	}
	return top
}

// tableRow maps line, counted from the table's header line (0), to the row under it.
func tableRow(t table.Model, line int) (int, bool) {
	i := line - 1 // the line under the header is visible row 0
	if i < 0 || i >= t.Height() {
		return 0, false
	}
	r := firstVisible(t) + i
	return r, r >= 0 && r < len(t.Rows())
}

// firstVisible is the table's scroll offset, which it does not expose: it re-renders a
// copy with a marker on the selected row and reads the cursor's line. It relies on the
// Selected style emitting reverse video and falls back to 0 when no line carries it.
func firstVisible(t table.Model) int {
	st := tableStyles(true)
	st.Selected = lipgloss.NewStyle().Reverse(true)
	t.SetStyles(st)
	lines := strings.Split(t.View(), "\n")
	for i := 1; i < len(lines); i++ { // line 0 is the header
		if strings.Contains(lines[i], "\x1b[7m") {
			return t.Cursor() - (i - 1)
		}
	}
	return 0
}
