package tui

import (
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/fakeapate/rhiz0me/operator/console"
)

// openNodeMsg asks the app to go home with node id selected. force drops staged edits.
type openNodeMsg struct {
	id    string
	force bool
}

// eventsModel is the events screen: every event the core holds, newest first.
type eventsModel struct {
	all       []console.EventView
	events    []console.EventView // filtered, newest first; the rows behind the table
	table     table.Model
	filter    textinput.Model
	filtering bool
	pane      viewport.Model
	paneOpen  bool
	paneID    int64
	width     int
	height    int
}

func newEvents() eventsModel {
	f := textinput.New()
	f.Prompt = "/"
	return eventsModel{
		table:  table.New(table.WithFocused(true), table.WithKeyMap(tableKeys())),
		filter: f,
		pane:   newPane(),
	}
}

func (e *eventsModel) setEvents(all []console.EventView) {
	e.all = all
	e.rebuild()
}

// rebuild applies the filter and keeps the cursor on the same event.
func (e *eventsModel) rebuild() {
	var keep int64 = -1
	if c := e.table.Cursor(); c >= 0 && c < len(e.events) {
		keep = e.events[c].ID
	}
	q := strings.ToLower(e.filter.Value())
	e.events = e.events[:0:0]
	var rows []table.Row
	cursor := 0
	for i := len(e.all) - 1; i >= 0; i-- {
		ev := e.all[i]
		if q != "" && !strings.Contains(strings.ToLower(ev.Type+"\x00"+ev.Message+"\x00"+ev.NodeID+"\x00"+ev.Severity), q) {
			continue
		}
		if ev.ID == keep {
			cursor = len(rows)
		}
		e.events = append(e.events, ev)
		rows = append(rows, table.Row{clock(ev.Ts), ev.Severity, ev.Type, shortID(ev.NodeID), ev.Message})
	}
	e.table.SetRows(rows)
	e.table.SetCursor(cursor)
	if e.paneOpen {
		e.resize(e.width, e.height) // the split follows the row count
		e.pane.SetContent(e.paneText())
	}
}

func (e eventsModel) paneText() string {
	for _, ev := range e.events {
		if ev.ID == e.paneID {
			return prettyJSON(ev.Data)
		}
	}
	return ""
}

func (e *eventsModel) resize(w, h int) {
	e.width, e.height = w, h
	inner := max(w-2, 1)
	cols := []table.Column{{Title: "TIME", Width: 8}, {Title: "SEVERITY", Width: 8}, {Title: "TYPE", Width: 16}, {Title: "NODE", Width: 8}, {Title: "MESSAGE"}}
	e.table.SetColumns(fitColumns(inner, cols))
	e.table.SetWidth(inner)
	th := max(h-3, 1) // border and title line
	if e.paneOpen {
		var ph int
		th, ph = splitPane(th, len(e.events))
		e.pane.SetHeight(ph)
	}
	e.table.SetHeight(th)
	if e.paneOpen && len(e.events) > 0 {
		e.table.SetCursor(e.table.Cursor()) // SetHeight does not scroll to the selected row
	}
	e.pane.SetWidth(inner)
}

func (e eventsModel) selected() (console.EventView, bool) {
	c := e.table.Cursor()
	if c < 0 || c >= len(e.events) {
		return console.EventView{}, false
	}
	return e.events[c], true
}

func (e *eventsModel) update(msg tea.KeyPressMsg, k keyMap) tea.Cmd {
	if e.filtering {
		switch {
		case msg.String() == "esc": // not Back: q must stay typeable
			e.filter.Reset()
		case key.Matches(msg, k.Open):
		default:
			var cmd tea.Cmd
			e.filter, cmd = e.filter.Update(msg)
			e.rebuild()
			return cmd
		}
		e.filtering = false
		e.filter.Blur()
		e.rebuild()
		return nil
	}
	switch {
	case key.Matches(msg, k.Back):
		switch {
		case e.paneOpen:
			e.paneOpen = false
			e.resize(e.width, e.height)
		case e.filter.Value() != "":
			e.filter.Reset()
			e.rebuild()
		}
	case key.Matches(msg, k.Filter):
		e.filtering = true
		return e.filter.Focus()
	case msg.String() == "o":
		ev, ok := e.selected()
		switch {
		case !ok:
		case ev.NodeID == "":
			return flashCmd("event has no node", true)
		default:
			return func() tea.Msg { return openNodeMsg{id: ev.NodeID} }
		}
	case key.Matches(msg, k.Open):
		if ev, ok := e.selected(); ok {
			e.paneOpen, e.paneID = true, ev.ID
			e.pane.GotoTop()
			e.resize(e.width, e.height)
			e.pane.SetContent(e.paneText())
		}
	case e.paneOpen:
		var cmd tea.Cmd
		e.pane, cmd = e.pane.Update(msg)
		return cmd
	default:
		var cmd tea.Cmd
		e.table, cmd = e.table.Update(msg)
		return cmd
	}
	return nil
}

// handle passes a non-key message to the filter input (cursor blink).
func (e *eventsModel) handle(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	e.filter, cmd = e.filter.Update(msg)
	return cmd
}

func (e eventsModel) view() string {
	head := titleStyle.Render("Events") + "  " + strconv.Itoa(len(e.events))
	if e.filtering || e.filter.Value() != "" {
		head += "  " + e.filter.View()
	}
	body := e.table.View()
	if e.paneOpen {
		body += "\n" + faintStyle.Render("event "+strconv.FormatInt(e.paneID, 10)+" data (esc closes)") + "\n" + e.pane.View()
	}
	return framePane(e.width, e.height, true, head+"\n"+body)
}

// clock is the local time of an RFC 3339 timestamp, "-" when it does not parse.
func clock(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return "-"
	}
	return t.Local().Format("15:04:05")
}
