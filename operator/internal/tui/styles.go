package tui

import (
	"charm.land/bubbles/v2/table"
	"charm.land/lipgloss/v2"
)

// The palette is the terminal's 16 ANSI colours, so the user's theme decides the shades.
var (
	errStyle    = lipgloss.NewStyle().Foreground(lipgloss.Red)
	okStyle     = lipgloss.NewStyle().Foreground(lipgloss.Green)
	warnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Yellow)
	accentStyle = lipgloss.NewStyle().Foreground(lipgloss.Blue).Bold(true)
	mutedStyle  = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
	faintStyle  = lipgloss.NewStyle().Faint(true)
	titleStyle  = lipgloss.NewStyle().Bold(true)
)

// paneBorder is the pane frame: accent when the pane has the keys, muted otherwise.
func paneBorder(focused bool) lipgloss.Style {
	c := lipgloss.BrightBlack
	if focused {
		c = lipgloss.Blue
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(c)
}

// tableStyles marks the selected row only in the focused table; Blur alone leaves it lit.
func tableStyles(focused bool) table.Styles {
	s := table.DefaultStyles()
	if focused {
		s.Selected = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Blue)
	} else {
		s.Selected = lipgloss.NewStyle()
	}
	return s
}
