package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"time"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fakeapate/rhiz0me/operator/console"
)

const (
	fetchTimeout = 60 * time.Second // the read goes over Tor
	maxFactName  = 36
)

// splitPane divides h lines between a table of rows and the pane open below it, less the
// pane's title line. The table keeps its header and its rows, up to a third of h.
func splitPane(h, rows int) (tableH, paneH int) {
	tableH = max(min(rows+1, h/3), 2)
	return tableH, max(h-tableH-1, 1)
}

// fetchKey names what a live fetch reads: a node and the tab that shows it.
type fetchKey struct {
	id  string
	tab tab
}

// fetchRequestMsg asks the app to fetch host facts.
type fetchRequestMsg fetchKey

// fetchDoneMsg is the result of a fetch; the core holds the data.
type fetchDoneMsg struct {
	fetchKey
	err error
}

func fetchCmd(core *console.Core, k fetchKey) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		if k.tab == tabSysinfo {
			return fetchDoneMsg{k, core.RefreshSysInfo(ctx, k.id)}
		}
		return fetchDoneMsg{k, core.RefreshInventory(ctx, k.id)}
	}
}

// infoKey handles r (fetch live) on Sysinfo and Inventory and enter (open the bottom
// pane) on Events.
func (d *detailModel) infoKey(msg tea.KeyPressMsg) (cmd tea.Cmd, handled bool) {
	if d.node == nil {
		return nil, false
	}
	switch s := msg.String(); {
	case s == "r" && (d.tab == tabSysinfo || d.tab == tabInventory):
		k := fetchKey{d.node.ID, d.tab}
		return func() tea.Msg { return fetchRequestMsg(k) }, true
	case s == "enter" && d.tab == tabEvents:
		if c := d.table.Cursor(); c >= 0 && c < len(d.evRows) {
			d.openPane(strconv.FormatInt(d.evRows[c].ID, 10))
		}
		return nil, true
	}
	return nil, false
}

func (d *detailModel) openPane(key string) {
	d.paneOpen, d.paneKey = true, key
	d.pane.GotoTop()
	d.refresh()
}

// fillPane renders the open event's data; it runs on every refresh.
func (d *detailModel) fillPane() {
	if !d.paneOpen {
		return
	}
	for _, e := range d.evRows {
		if strconv.FormatInt(e.ID, 10) == d.paneKey {
			d.pane.SetContent(prettyJSON(e.Data))
		}
	}
}

// inventoryStatus is the line below the hardware facts. Without facts it stands alone and
// wraps, so a long error stays readable.
func (d detailModel) inventoryStatus(now time.Time) string {
	if d.refreshing {
		return d.spin.View() + " fetching"
	}
	if !d.invOK {
		return faintStyle.Render("not fetched yet, r to fetch")
	}
	when := age(d.inv.FetchedAt.Format(time.RFC3339), now)
	switch {
	case d.inv.Err == "":
		return faintStyle.Render("fetched " + when + ", r fetch again")
	case len(d.inv.Facts) == 0:
		return errStyle.Width(d.width).Render("fetch failed: " + d.inv.Err + "\nr to retry")
	}
	return errStyle.Render("values from " + when + ", fetch failed: " + d.inv.Err)
}

// fetchHint is the line below the facts: the spinner while a fetch runs, else the key.
func (d detailModel) fetchHint() string {
	if d.refreshing {
		return d.spin.View() + " fetching"
	}
	return faintStyle.Render("r fetch live")
}

// factRows lays out facts as a two-column table as wide as its longest label.
func factRows(w int, facts []console.Fact) ([]table.Column, []table.Row) {
	nameW := len("NAME")
	rows := make([]table.Row, len(facts))
	for i, f := range facts {
		nameW = max(nameW, lipgloss.Width(f.Label))
		rows[i] = table.Row{f.Label, f.Value}
	}
	return fitColumns(w, []table.Column{{Title: "NAME", Width: min(nameW, maxFactName)}, {Title: "VALUE"}}), rows
}

// prettyJSON indents s when it is JSON and returns it as is otherwise.
func prettyJSON(s string) string {
	if s == "" {
		return faintStyle.Render("no data")
	}
	var b bytes.Buffer
	if json.Indent(&b, []byte(s), "", "  ") != nil {
		return s
	}
	return b.String()
}
