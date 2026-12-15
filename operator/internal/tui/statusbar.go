package tui

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"

	"github.com/fakeapate/rhiz0me/operator/console"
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

// footerLine renders key and description pairs, led by the always-present help and tab keys so truncation drops action hints first.
func footerLine(bs []key.Binding) string {
	parts := []string{accentStyle.Render("?") + " help", accentStyle.Render("tab") + " tabs"}
	for _, b := range bs {
		if b.Enabled() {
			parts = append(parts, accentStyle.Render(b.Help().Key)+" "+b.Help().Desc)
		}
	}
	return strings.Join(parts, "  ")
}

// statusBar is the bottom line: the flash message, the connection status, the active
// tab's keys. The first two are cut to leave the keys room, down to a third of the width,
// and the line is cut to the terminal width.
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
	keys := footerLine(a.tabs()[a.active].footer(a.keys))
	line := keys
	if len(parts) > 0 {
		room := max(a.width-lipgloss.Width(keys)-5, a.width/3) // 5: the leading space and the gap
		line = lipgloss.NewStyle().MaxWidth(max(room, 1)).Render(strings.Join(parts, "    ")) + "    " + keys
	}
	return lipgloss.NewStyle().MaxWidth(max(a.width, 1)).Render(" " + line)
}
