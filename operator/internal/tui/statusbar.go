package tui

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/fakeapate/rhiz0me/operator/console"
)

var (
	errStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	faintStyle = lipgloss.NewStyle().Faint(true)
	titleStyle = lipgloss.NewStyle().Bold(true)
)

// statusText is the connection part of the status bar: the factory sync state, then
// the monitor notice while the core is disconnected.
func statusText(snap console.Snapshot, now time.Time) string {
	var parts []string
	switch {
	case snap.FactorySyncError != "":
		parts = append(parts, errStyle.Render("factory: "+snap.FactorySyncError))
	case snap.LastSyncedAt != "":
		if a := age(snap.LastSyncedAt, now); a != "-" {
			parts = append(parts, "factory: synced "+a)
		}
	}
	switch {
	case snap.Connected:
	case snap.LastError == "": // before the first connection attempt finishes
		parts = append(parts, faintStyle.Render("connecting"))
	default:
		parts = append(parts, errStyle.Render("monitor unreachable, retrying"))
	}
	return strings.Join(parts, "  ")
}

// statusBar is the bottom line: the flash message, the connection status, the short help.
func (a app) statusBar() string {
	var parts []string
	if a.flashText != "" {
		s := a.flashText
		if a.flashErr {
			s = errStyle.Render(s)
		}
		parts = append(parts, s)
	}
	if s := statusText(a.snap, time.Now()); s != "" {
		parts = append(parts, s)
	}
	parts = append(parts, a.help.View(a.keys))
	return " " + strings.Join(parts, "    ")
}
