package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/fakeapate/rhiz0me/operator/console"
)

const pushTimeout = 30 * time.Second

// openConfirmMsg asks the app to open a confirmDialog.
type openConfirmMsg struct {
	question string
	onYes    tea.Cmd
}

// confirmYesMsg is the dialog's yes answer; the app closes it and runs onYes.
type confirmYesMsg struct{ onYes tea.Cmd }

// replayKeyMsg re-runs a key press after the staged edits were discarded.
type replayKeyMsg struct{ key tea.KeyPressMsg }

// flashMsg shows text in the status bar.
type flashMsg struct {
	text  string
	isErr bool
}

// pushRequestMsg asks the app to push cfg to node id.
type pushRequestMsg struct {
	id  string
	cfg console.ConfigView
}

// pushDoneMsg is the result of a push.
type pushDoneMsg struct {
	id      string
	pending bool // saved as intent, the node is offline
	err     error
}

func confirm(question string, onYes tea.Cmd) tea.Cmd {
	return func() tea.Msg { return openConfirmMsg{question: question, onYes: onYes} }
}

func flashCmd(text string, isErr bool) tea.Cmd {
	return func() tea.Msg { return flashMsg{text: text, isErr: isErr} }
}

// pushCmd sends cfg through the core, which re-fetches the node on success.
func pushCmd(core *console.Core, id string, cfg console.ConfigView) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		defer cancel()
		_, pending, err := core.PushConfig(ctx, id, cfg)
		return pushDoneMsg{id: id, pending: pending, err: err}
	}
}

// confirmDialog asks a yes/no question; y runs onYes, n or esc closes.
type confirmDialog struct {
	question string
	onYes    tea.Cmd
}

func (d confirmDialog) Init() tea.Cmd { return nil }
func (d confirmDialog) title() string { return "Confirm" }

func (d confirmDialog) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "y":
			return d, func() tea.Msg { return confirmYesMsg{onYes: d.onYes} }
		case "n", "esc":
			return d, closeOverlay
		}
	}
	return d, nil
}

func (d confirmDialog) View() tea.View {
	return tea.NewView(d.question + "\n\n" + faintStyle.Render("y yes  n no"))
}

// configForm is an overlay of labeled text inputs. enter validates through submit and
// closes on success; on error the form stays open and shows the message.
type configForm struct {
	heading string
	labels  []string
	inputs  []textinput.Model
	focus   int
	err     string
	submit  func(vals []string) error
}

func newConfigForm(heading string, labels, initial []string, submit func([]string) error) *configForm {
	f := &configForm{heading: heading, labels: labels, submit: submit}
	for i := range labels {
		ti := textinput.New()
		ti.Prompt = ""
		ti.SetWidth(30)
		if i < len(initial) {
			ti.SetValue(initial[i])
		}
		f.inputs = append(f.inputs, ti)
	}
	f.inputs[0].Focus()
	return f
}

func (f *configForm) Init() tea.Cmd { return nil }
func (f *configForm) title() string { return f.heading }

func (f *configForm) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "esc":
			return f, closeOverlay
		case "tab", "shift+tab":
			f.inputs[f.focus].Blur()
			step := 1
			if k.String() == "shift+tab" {
				step = len(f.inputs) - 1
			}
			f.focus = (f.focus + step) % len(f.inputs)
			return f, f.inputs[f.focus].Focus()
		case "enter":
			vals := make([]string, len(f.inputs))
			for i, in := range f.inputs {
				vals[i] = strings.TrimSpace(in.Value())
			}
			if err := f.submit(vals); err != nil {
				f.err = err.Error()
				return f, nil
			}
			return f, closeOverlay
		}
	}
	var cmd tea.Cmd
	f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
	return f, cmd
}

func (f *configForm) View() tea.View {
	var b strings.Builder
	for i, in := range f.inputs {
		fmt.Fprintf(&b, "%-8s %s\n", f.labels[i], in.View())
	}
	if f.err != "" {
		b.WriteString(errStyle.Render(f.err) + "\n")
	}
	b.WriteString(faintStyle.Render("enter save  tab next field  esc cancel"))
	return tea.NewView(b.String())
}

// detailKey handles the Ports and Inventory editing keys. handled is false for any
// other key or tab.
func (h *homeModel) detailKey(msg tea.KeyPressMsg) (cmd tea.Cmd, handled bool) {
	d := &h.detail
	if d.node == nil || (d.tab != tabPorts && d.tab != tabInventory) {
		return nil, false
	}
	n := *d.node
	switch msg.String() {
	case "a", "e", "x", "u", "U", "p":
		if d.pushing {
			return flashCmd("push in progress", true), true
		}
	}
	row, hasRow := d.selectedRow()
	ports := d.tab == tabPorts
	switch msg.String() {
	case "a":
		return h.openForm(n, ports, nil), true
	case "e":
		if !ports || !hasRow || row.State == stateStagedRemove {
			return nil, true
		}
		return h.openForm(n, true, &row), true
	case "x":
		if !hasRow {
			return nil, true
		}
		if ports {
			d.ensureStage().removePort(row.Key)
		} else {
			d.ensureStage().removeInventory(row.Key)
		}
	case "u":
		if !hasRow || d.stage == nil {
			return nil, true
		}
		if ports {
			d.stage.undoPort(row.Key)
		} else {
			d.stage.undoInventory(row.Key)
		}
	case "U":
		if d.stage == nil {
			return nil, true
		}
		d.stage.undoAll()
	case "p":
		if d.stage == nil || d.stage.count() == 0 {
			return flashCmd("nothing to push", false), true
		}
		id, cfg := n.ID, d.stage.result()
		d.pushing = true
		return func() tea.Msg { return pushRequestMsg{id: id, cfg: cfg} }, true
	default:
		return nil, false
	}
	d.dropEmptyStage()
	d.refresh()
	return nil, true
}

// openForm opens the add form, or the edit form when row is set (the port is fixed).
func (h *homeModel) openForm(n console.NodeView, ports bool, row *configRow) tea.Cmd {
	s := h.detail.ensureStage()
	var f *configForm
	switch {
	case !ports:
		f = newConfigForm("Add inventory path", []string{"path"}, nil, func(v []string) error {
			return s.addInventory(v[0])
		})
	case row != nil:
		f = newConfigForm("Edit port "+row.Key, []string{"target"}, []string{row.Value}, func(v []string) error {
			return s.setPort(row.Key, v[0], console.MgmtPortOrDefault(n.MgmtPort))
		})
	default:
		f = newConfigForm("Add port", []string{"port", "target"}, nil, func(v []string) error {
			return s.setPort(v[0], v[1], console.MgmtPortOrDefault(n.MgmtPort))
		})
	}
	return func() tea.Msg { return openFormMsg{f} }
}

// openFormMsg asks the app to open a form overlay.
type openFormMsg struct{ form *configForm }
