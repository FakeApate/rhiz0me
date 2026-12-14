package tui

import (
	"fmt"
	"slices"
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

// helpOverlay lists every key by screen in columns that fit the terminal height; any key
// closes it.
type helpOverlay struct {
	groups []helpGroup
	height int // rows available for the columns
}

// newHelpOverlay builds the groups from the tabs' own key sets for a terminal h rows tall.
func newHelpOverlay(k keyMap, h int) helpOverlay {
	scroll, open, closeTab := buildKeys()
	dash := slices.Concat(homeListKeys(k), homeNavKeys(), []key.Binding{k.JumpTab}, homeEditKeys(k), []key.Binding{k.Fetch})
	return helpOverlay{height: h - 6, groups: []helpGroup{
		{"Global", []key.Binding{k.NextTab, k.PrevTab, k.CloseTab, k.Builds, k.Events, k.Help, k.Quit}},
		{"Dashboard", dash},
		{"Events", eventsKeys(k)},
		{"Builds", buildsKeys()},
		{"Build", []key.Binding{scroll, open, closeTab}},
	}}
}

func (o helpOverlay) Init() tea.Cmd { return nil }

func (o helpOverlay) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		return o, closeOverlay
	}
	return o, nil
}

// block renders one group: its heading, then a key and description per line.
func (g helpGroup) block() string {
	lines := []string{accentStyle.Render(g.name)}
	for _, k := range g.keys {
		lines = append(lines, fmt.Sprintf("  %-10s %s", k.Help().Key, k.Help().Desc))
	}
	return strings.Join(lines, "\n")
}

// View fills a column with groups until the next would not fit the height, then starts
// the next column.
// shortcut: columns that are wider than the terminal are cut, not wrapped.
func (o helpOverlay) View() tea.View {
	var cols []string
	var cur []string
	used := 0
	flush := func() {
		if len(cur) > 0 {
			cols = append(cols, strings.Join(cur, "\n\n"))
			cur, used = nil, 0
		}
	}
	for _, g := range o.groups {
		blk := g.block()
		h := lipgloss.Height(blk)
		if len(cur) > 0 && used+1+h > o.height {
			flush()
		}
		if len(cur) > 0 {
			used++
		}
		cur = append(cur, blk)
		used += h
	}
	flush()
	var parts []string
	for _, c := range cols {
		parts = append(parts, lipgloss.NewStyle().MarginRight(3).Render(c))
	}
	return tea.NewView(lipgloss.JoinHorizontal(lipgloss.Top, parts...))
}

func (o helpOverlay) title() string { return "Keys" }
