package tui

import (
	"charm.land/bubbles/v2/help"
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

// helpOverlay lists every key; any key closes it.
type helpOverlay struct {
	help help.Model
	keys keyMap
}

func (o helpOverlay) Init() tea.Cmd { return nil }

func (o helpOverlay) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		return o, closeOverlay
	}
	return o, nil
}

func (o helpOverlay) View() tea.View { return tea.NewView(o.help.FullHelpView(o.keys.FullHelp())) }

func (o helpOverlay) title() string { return "Keys" }
