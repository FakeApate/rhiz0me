package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// overlay is a dialog drawn over the current screen. While one is open it receives
// every key; it closes itself by returning closeOverlay as a command.
type overlay interface {
	tea.Model
	title() string
}

// closeOverlayMsg tells the app to drop the open overlay.
type closeOverlayMsg struct{}

func closeOverlay() tea.Msg { return closeOverlayMsg{} }

var dialogStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)

// withOverlay opens o over the current screen, replacing any open overlay.
func (a app) withOverlay(o overlay) app {
	a.overlay = o
	return a
}

// renderOverlay draws dialog centered over bg, a w by h screen.
func renderOverlay(bg string, w, h int, dialog string) string {
	x := max((w-lipgloss.Width(dialog))/2, 0)
	y := max((h-lipgloss.Height(dialog))/2, 0)
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(bg),
		lipgloss.NewLayer(dialog).X(x).Y(y).Z(1),
	).Render()
}

// frameDialog wraps an overlay's view in the dialog border with its title on top.
func frameDialog(o overlay) string {
	return dialogStyle.Render(titleStyle.Render(o.title()) + "\n\n" + o.View().Content)
}

// helpGroup is a titled list of keys in the help overlay.
type helpGroup struct {
	name string
	keys []key.Binding
}

// helpOverlay lists every key by screen; any key closes it.
type helpOverlay struct{ groups []helpGroup }

func newHelpOverlay(k keyMap) helpOverlay {
	return helpOverlay{groups: []helpGroup{
		{"Global", []key.Binding{k.NextTab, k.PrevTab, k.JumpTab, k.CloseTab, k.Mint, k.Builds, k.Events, k.Help, k.Quit}},
		{"Dashboard", []key.Binding{k.Open, k.Filter, k.Back, k.FocusLeft, k.FocusRight, k.PrevSub, k.NextSub,
			k.Download, k.Copy, k.Revoke, k.Add, k.Edit, k.Remove, k.Undo, k.UndoAll, k.Push, k.Fetch}},
		{"Events", []key.Binding{k.Open, k.OpenNode, k.Filter}},
		{"Builds", []key.Binding{k.Open, k.Fetch}},
		{"Build", []key.Binding{k.Open, k.Back}},
	}}
}

func (o helpOverlay) Init() tea.Cmd { return nil }

func (o helpOverlay) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		return o, closeOverlay
	}
	return o, nil
}

func (o helpOverlay) View() tea.View {
	var b strings.Builder
	for i, g := range o.groups {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(accentStyle.Render(g.name) + "\n")
		for _, k := range g.keys {
			fmt.Fprintf(&b, "  %-12s %s\n", k.Help().Key, k.Help().Desc)
		}
	}
	return tea.NewView(strings.TrimRight(b.String(), "\n"))
}

func (o helpOverlay) title() string { return "Keys" }
