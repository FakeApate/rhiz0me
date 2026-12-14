package tui

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

// tabInfo is what the tab bar and the footer need from a workspace tab.
type tabInfo interface {
	title() string
	closable() bool
	footer(k keyMap) []key.Binding // the tab's own keys for the footer
	typing() bool                  // a text input has the keys
}

// The fixed tabs come first; build tabs follow from firstBuildTab in opening order.
const (
	tabDashboard = iota
	tabEventsLog
	tabBuildsList
	firstBuildTab
)

// tabBarHeight is the titles line and its bottom border.
const tabBarHeight = 2

func (homeModel) title() string    { return "Dashboard" }
func (homeModel) closable() bool   { return false }
func (h homeModel) typing() bool   { return h.filtering }
func (eventsModel) title() string  { return "Events" }
func (eventsModel) closable() bool { return false }
func (e eventsModel) typing() bool { return e.filtering }
func (buildsModel) title() string  { return "Builds" }
func (buildsModel) closable() bool { return false }
func (buildsModel) typing() bool   { return false }

// hint is a footer binding with its own help text.
func hint(keys, desc string, ks ...string) key.Binding {
	return key.NewBinding(key.WithKeys(ks...), key.WithHelp(keys, desc))
}

// The per-tab key sets are the one source for both the footer, which picks by state, and
// the help overlay, which lists them all.
var (
	keyApply = hint("enter", "apply", "enter")
	keyClear = hint("esc", "clear", "esc")
)

func homeListKeys(k keyMap) []key.Binding {
	return []key.Binding{hint("enter/→", "open", "enter"), k.Filter, k.Mint, k.Download, k.Copy, k.Revoke}
}

func homeNavKeys() []key.Binding {
	return []key.Binding{hint("←", "back", "left"), hint("[ ]", "sub-tab", "[")}
}

func homeEditKeys(k keyMap) []key.Binding {
	return []key.Binding{k.Add, k.Edit, k.Remove, k.Undo, k.UndoAll, k.Push}
}

func eventsKeys(k keyMap) []key.Binding {
	return []key.Binding{hint("enter", "data", "enter"), hint("o", "open node", "o"), k.Filter}
}

func buildsKeys() []key.Binding {
	return []key.Binding{hint("enter", "open", "enter"), hint("r", "refresh", "r")}
}

func buildKeys() (scroll, open, closeTab key.Binding) {
	return hint("ctrl+d/u", "scroll", "ctrl+d"), hint("enter", "open node", "enter"), hint("q", "close", "q")
}

func (h homeModel) footer(k keyMap) []key.Binding {
	switch {
	case h.filtering:
		return []key.Binding{keyApply, keyClear}
	case h.focus == paneList:
		return homeListKeys(k)
	case h.detail.tab <= tabInventory:
		return append(homeNavKeys(), homeEditKeys(k)...)
	}
	return homeNavKeys()
}

func (e eventsModel) footer(k keyMap) []key.Binding {
	if e.filtering {
		return []key.Binding{keyApply, keyClear}
	}
	return eventsKeys(k)
}

func (buildsModel) footer(keyMap) []key.Binding { return buildsKeys() }

func (b *buildModel) title() string {
	prefix := ""
	switch {
	case b.following:
		prefix = b.spin.View() + " "
	case b.state == "succeeded":
		prefix = "✓ "
	case b.state == "failed":
		prefix = "✗ "
	}
	return prefix + "build " + shortID(b.nodeID)
}

// closable is true once no watch is live, so a broken watch never pins the tab.
func (b *buildModel) closable() bool { return !b.following }
func (b *buildModel) typing() bool   { return false }

func (b *buildModel) footer(keyMap) []key.Binding {
	scroll, open, closeTab := buildKeys()
	switch {
	case b.following:
		return []key.Binding{scroll}
	case b.state == "succeeded":
		return []key.Binding{open, closeTab}
	}
	return []key.Binding{closeTab}
}

func (a *app) tabs() []tabInfo {
	t := []tabInfo{a.home, a.events, a.builds}
	for _, b := range a.buildTabs {
		t = append(t, b)
	}
	return t
}

// bodyHeight is the height left for the active tab under the tab bar and above the
// status bar.
func (a *app) bodyHeight() int { return max(a.height-tabBarHeight-1, 1) }

// buildTab finds the tab following jobID: its tab index and model, or -1 and nil.
func (a *app) buildTab(jobID string) (int, *buildModel) {
	for i, b := range a.buildTabs {
		if b.jobID == jobID {
			return firstBuildTab + i, b
		}
	}
	return -1, nil
}

// openBuildTab focuses the job's tab, opening it and starting its watch when there is
// none yet.
func (a *app) openBuildTab(m openBuildMsg) tea.Cmd {
	if i, _ := a.buildTab(m.jobID); i >= 0 {
		a.active = i
		return nil
	}
	a.buildGen++
	b := newBuild(m, a.buildGen)
	b.resize(a.width, a.bodyHeight())
	a.buildTabs = append(a.buildTabs, b)
	a.active = firstBuildTab + len(a.buildTabs) - 1
	return b.start(a.deps.Factory)
}

// closeTab closes build tab i and focuses its left neighbour when it was active. Fixed
// tabs never close; a build tab still following refuses with a flash.
func (a *app) closeTab(i int) tea.Cmd {
	if i < firstBuildTab || i >= firstBuildTab+len(a.buildTabs) {
		return nil
	}
	b := a.buildTabs[i-firstBuildTab]
	if !b.closable() {
		return a.flash("build still running", true)
	}
	b.stop()
	k := i - firstBuildTab
	a.buildTabs = slices.Concat(a.buildTabs[:k], a.buildTabs[k+1:])
	if a.active >= i {
		a.active--
	}
	return nil
}

// cycleTab moves the active tab by d, wrapping at both ends.
func (a *app) cycleTab(d int) {
	n := firstBuildTab + len(a.buildTabs)
	a.active = (a.active + d + n) % n
}

// tabBar renders the titles on one line over a muted rule.
func (a *app) tabBar() string {
	var b strings.Builder
	for i, t := range a.tabs() {
		s := mutedStyle
		if i == a.active {
			s = accentStyle.Underline(true)
		}
		b.WriteString(s.Padding(0, 2).Render(t.title()))
	}
	return b.String() + "\n" + mutedStyle.Render(strings.Repeat("─", max(a.width, 1)))
}
