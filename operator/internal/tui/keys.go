package tui

import (
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/viewport"
)

// keyMap holds the app-wide bindings. It implements help.KeyMap for the status bar
// and the keys overlay; screens add their own bindings next to these.
type keyMap struct {
	Open                   key.Binding
	Back                   key.Binding
	Filter                 key.Binding
	NextTab                key.Binding
	PrevTab                key.Binding
	CloseTab               key.Binding
	JumpTab                key.Binding
	PrevSub, NextSub       key.Binding
	FocusLeft, FocusRight  key.Binding
	Help                   key.Binding
	Quit                   key.Binding
	Download, Copy, Revoke key.Binding
	Mint, Builds, Events   key.Binding
	Add, Edit, Remove      key.Binding
	Undo, UndoAll, Push    key.Binding
	Fetch, OpenNode        key.Binding
}

func newKeyMap() keyMap {
	dl, cp, rv := newActionKeys()
	return keyMap{
		Download: dl, Copy: cp, Revoke: rv,
		Mint:       key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "mint")),
		Builds:     key.NewBinding(key.WithKeys("b"), key.WithHelp("b", "builds")),
		Events:     key.NewBinding(key.WithKeys("E"), key.WithHelp("E", "events")),
		Add:        key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "add")),
		Edit:       key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "edit port")),
		Remove:     key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "remove")),
		Undo:       key.NewBinding(key.WithKeys("u"), key.WithHelp("u", "undo")),
		UndoAll:    key.NewBinding(key.WithKeys("U"), key.WithHelp("U", "undo all")),
		Push:       key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "push")),
		Fetch:      key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "fetch live")),
		OpenNode:   key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "open node")),
		Open:       key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open")),
		Back:       key.NewBinding(key.WithKeys("esc", "q"), key.WithHelp("esc/q", "back")),
		PrevSub:    key.NewBinding(key.WithKeys("["), key.WithHelp("[", "previous sub-tab")),
		NextSub:    key.NewBinding(key.WithKeys("]"), key.WithHelp("]", "next sub-tab")),
		FocusLeft:  key.NewBinding(key.WithKeys("left", "h"), key.WithHelp("←/h", "focus list")),
		FocusRight: key.NewBinding(key.WithKeys("right", "l"), key.WithHelp("→/l", "focus detail")),
		Filter:     key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter")),
		NextTab:    key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next tab")),
		PrevTab:    key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "previous tab")),
		CloseTab:   key.NewBinding(key.WithKeys("ctrl+w"), key.WithHelp("ctrl+w", "close tab")),
		JumpTab:    key.NewBinding(key.WithKeys("1", "2", "3", "4", "5"), key.WithHelp("1-5", "jump to tab")),
		Help:       key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		Quit:       key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "quit")),
	}
}

func (k keyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Mint, k.Builds, k.Events, k.Filter, k.Help, k.Quit}
}

func (k keyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Open, k.Back, k.Filter},
		{k.NextTab, k.PrevTab, k.CloseTab},
		{k.PrevSub, k.NextSub, k.JumpTab, k.FocusLeft, k.FocusRight},
		{k.Mint, k.Builds, k.Events},
		{k.Download, k.Copy, k.Revoke},
		{k.Add, k.Edit, k.Remove, k.Undo, k.UndoAll, k.Push},
		{k.Fetch, k.OpenNode},
		{k.Help, k.Quit},
	}
}

// tableKeys is the table navigation without the bare letter keys the default binds (b, f,
// u, d, space), which the screens use for actions.
func tableKeys() table.KeyMap {
	km := table.DefaultKeyMap()
	km.PageUp.SetKeys("pgup", "ctrl+b")
	km.PageDown.SetKeys("pgdown", "ctrl+f")
	km.HalfPageUp.SetKeys("ctrl+u")
	km.HalfPageDown.SetKeys("ctrl+d")
	return km
}

// paneKeys is the viewport navigation without the bare letter keys the default binds (b, f,
// u, d, space), which the screens use for actions.
func paneKeys() viewport.KeyMap {
	km := viewport.DefaultKeyMap()
	km.PageUp.SetKeys("pgup", "ctrl+b")
	km.PageDown.SetKeys("pgdown", "ctrl+f")
	km.HalfPageUp.SetKeys("ctrl+u")
	km.HalfPageDown.SetKeys("ctrl+d")
	km.Left.SetKeys("shift+left")
	km.Right.SetKeys("shift+right")
	return km
}

// newPane is a viewport with paneKeys.
func newPane() viewport.Model {
	v := viewport.New()
	v.KeyMap = paneKeys()
	return v
}
