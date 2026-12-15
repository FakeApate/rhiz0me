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
	fetchTimeout = 60 * time.Second // GetSysInfo goes over Tor
	fileRefresh  = 10 * time.Second // pause between fetches while a file is open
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
		return fetchDoneMsg{k, core.RefreshHostSources(ctx, k.id)}
	}
}

// infoKey handles r (fetch live) on Sysinfo and Inventory and enter (open the bottom
// pane) on Inventory and Events.
func (d *detailModel) infoKey(msg tea.KeyPressMsg) (cmd tea.Cmd, handled bool) {
	if d.node == nil {
		return nil, false
	}
	switch s := msg.String(); {
	case s == "r" && (d.tab == tabSysinfo || d.tab == tabInventory):
		k := fetchKey{d.node.ID, d.tab}
		return func() tea.Msg { return fetchRequestMsg(k) }, true
	case s == "enter" && d.tab == tabInventory:
		if row, ok := d.selectedRow(); ok {
			d.openPane(row.Key)
			if _, cached := d.host.Files[row.Key]; !cached { // configured after the last fetch
				k := fetchKey{d.node.ID, d.tab}
				return func() tea.Msg { return fetchRequestMsg(k) }, true
			}
		}
		return nil, true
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

func (d detailModel) paneTitle() string {
	if d.tab == tabEvents {
		return "event " + d.paneKey
	}
	return d.paneKey
}

// fillPane renders the open pane's text; it runs on every refresh so a finished fetch
// updates the contents in place.
func (d *detailModel) fillPane() {
	if !d.paneOpen {
		return
	}
	switch d.tab {
	case tabInventory:
		d.pane.SetContent(d.inventoryText(d.paneKey, time.Now()))
	case tabEvents:
		for _, e := range d.evRows {
			if strconv.FormatInt(e.ID, 10) == d.paneKey {
				d.pane.SetContent(prettyJSON(e.Data))
			}
		}
	}
}

// inventoryText is the contents pane for one inventory path: the fetch time, or the
// error with any older contents and their age.
func (d detailModel) inventoryText(path string, now time.Time) string {
	if !d.hostOK && d.refreshing {
		return faintStyle.Render("fetching…")
	}
	if !d.hostOK {
		return faintStyle.Render("not fetched yet, r to fetch")
	}
	when := age(d.host.FetchedAt.Format(time.RFC3339), now)
	head := "fetched " + when
	if d.host.Err != "" {
		head = errStyle.Render("fetch failed: "+d.host.Err) + "\n"
		if d.host.FetchedAt.IsZero() {
			return head + faintStyle.Render("no contents yet, r to retry")
		}
		head += faintStyle.Render("older contents, fetched " + when)
	} else {
		head = faintStyle.Render(head)
	}
	body, ok := d.host.Files[path]
	if !ok {
		body = "no contents for " + path + ": not applied yet, or the node cannot read it"
		if d.refreshing {
			body = faintStyle.Render("fetching…")
		}
	}
	return head + "\n" + body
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
