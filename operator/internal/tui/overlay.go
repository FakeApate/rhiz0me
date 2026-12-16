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
// every key and click; it closes itself by returning closeOverlay as a command.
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
// or click closes it.
type helpOverlay struct {
	groups []helpGroup
	height int // rows available for the columns
}

// newHelpOverlay builds the groups from the tabs' own key sets for a terminal h rows tall.
func newHelpOverlay(k keyMap, h int) helpOverlay {
	scroll, open, closeTab := buildKeys()
	nav := []key.Binding{k.JumpTab, hint("h/l ←/→", "focus", "h"), hint("shift+←/→", "scroll", "shift+left"),
		hint("ctrl+f/b", "page", "ctrl+f"), hint("g/G", "top/bottom", "g")}
	dash := slices.Concat(homeListKeys(k), homeNavKeys(), nav, homeEditKeys(k), []key.Binding{k.Fetch})
	return helpOverlay{height: h - 6, groups: []helpGroup{
		{"Global", []key.Binding{k.NextTab, k.PrevTab, k.CloseTab, k.Builds, k.Events, k.Mint, k.Back, k.Help, k.Quit}},
		{"Dashboard", dash},
		{"Events", eventsKeys(k)},
		{"Builds", buildsKeys()},
		{"Build", []key.Binding{scroll, open, closeTab}},
	}}
}

func (o helpOverlay) Init() tea.Cmd { return nil }

func (o helpOverlay) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.MouseClickMsg:
		return o, closeOverlay
	}
	return o, nil
}

// block renders one group: its heading, then a key and description per line.
func (g helpGroup) block() string {
	lines := []string{accentStyle.Render(g.name)}
	for _, k := range g.keys {
		lines = append(lines, fmt.Sprintf("  %-9s %s", k.Help().Key, k.Help().Desc))
	}
	return strings.Join(lines, "\n")
}

// View flows the groups' lines down columns of the available height. A group that runs
// on into the next column repeats its heading there; a column never starts with a gap or
// ends on a heading.
// shortcut: columns that are wider than the terminal are cut, not wrapped.
func (o helpOverlay) View() tea.View {
	var lines []string
	var head []int // the index of each line's group heading, -1 for a gap
	for i, g := range o.groups {
		if i > 0 {
			lines, head = append(lines, ""), append(head, -1)
		}
		h := len(lines)
		for _, l := range strings.Split(g.block(), "\n") {
			lines, head = append(lines, l), append(head, h)
		}
	}
	var cols []string
	for at := 0; at < len(lines); {
		if head[at] < 0 {
			at++
		}
		col := []string{}
		if head[at] != at { // a group running on from the previous column
			col = append(col, lines[head[at]])
		}
		n := min(max(o.height-len(col), 2), len(lines)-at)
		if at+n < len(lines) && head[at+n-1] == at+n-1 {
			n--
		}
		if len(cols) > 0 {
			cols = append(cols, "  ")
		}
		cols = append(cols, strings.Join(append(col, lines[at:at+n]...), "\n"))
		at += n
	}
	return tea.NewView(lipgloss.JoinHorizontal(lipgloss.Top, cols...))
}

func (o helpOverlay) title() string { return "Keys" }
