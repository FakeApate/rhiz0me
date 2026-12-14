package tui

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/fakeapate/rhiz0me/operator/console"
)

type rowState string

const (
	stateApplied      rowState = ""
	stateStagedAdd    rowState = "staged add"
	stateStagedChange rowState = "staged change"
	stateStagedRemove rowState = "staged remove"
	statePushed       rowState = "pushed"
)

// configRow is one displayed port or inventory entry. Inventory rows leave Value empty.
type configRow struct {
	Key, Value string
	State      rowState
}

// edit is a staged change to one key: a new value, or a removal.
type edit struct {
	val string
	del bool
}

// staged holds unpushed edits over the config the node is converging to.
type staged struct {
	base  console.ConfigView
	ports map[string]edit
	inv   map[string]edit
}

func newStaged(n console.NodeView) *staged {
	base := n.Config
	if n.Pending || len(n.Desired.Ports) > 0 || len(n.Desired.Inventory) > 0 {
		base = n.Desired
	}
	return &staged{base: base, ports: map[string]edit{}, inv: map[string]edit{}}
}

func (s *staged) setPort(key, target string, mgmt int) error {
	k, err := validPort(key, mgmt)
	if err != nil {
		return err
	}
	if err := validTarget(target); err != nil {
		return err
	}
	if old, ok := s.base.Ports[k]; ok && old == target {
		delete(s.ports, k)
		return nil
	}
	s.ports[k] = edit{val: target}
	return nil
}

func (s *staged) removePort(key string) {
	if _, ok := s.base.Ports[key]; ok {
		s.ports[key] = edit{del: true}
	} else {
		delete(s.ports, key)
	}
}

func (s *staged) addInventory(path string) error {
	if err := validInventoryPath(path, s.currentInventory()); err != nil {
		return err
	}
	p := strings.TrimSpace(path)
	if slices.Contains(s.base.Inventory, p) {
		delete(s.inv, p) // re-adding a staged removal
		return nil
	}
	s.inv[p] = edit{}
	return nil
}

func (s *staged) removeInventory(path string) {
	if slices.Contains(s.base.Inventory, path) {
		s.inv[path] = edit{del: true}
	} else {
		delete(s.inv, path)
	}
}

func (s *staged) undoPort(key string)    { delete(s.ports, key) }
func (s *staged) undoInventory(p string) { delete(s.inv, p) }
func (s *staged) undoAll()               { clear(s.ports); clear(s.inv) }
func (s *staged) count() int             { return len(s.ports) + len(s.inv) }

func (s *staged) currentInventory() []string {
	return s.result().Inventory
}

// result is the base with every staged edit applied.
func (s *staged) result() console.ConfigView {
	ports := maps.Clone(s.base.Ports)
	if ports == nil {
		ports = map[string]string{}
	}
	for k, e := range s.ports {
		if e.del {
			delete(ports, k)
		} else {
			ports[k] = e.val
		}
	}
	var inv []string
	for _, p := range s.base.Inventory {
		if e, ok := s.inv[p]; !ok || !e.del {
			inv = append(inv, p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(s.inv)) {
		if !s.inv[p].del && !slices.Contains(s.base.Inventory, p) {
			inv = append(inv, p)
		}
	}
	return console.ConfigView{Ports: ports, Inventory: inv}
}

func (s *staged) portRows(n console.NodeView) []configRow {
	keys := map[string]bool{}
	for _, m := range []map[string]string{s.base.Ports, n.Config.Ports} {
		for k := range m {
			keys[k] = true
		}
	}
	for k := range s.ports {
		keys[k] = true
	}
	var rows []configRow
	for k := range keys {
		base, inBase := s.base.Ports[k]
		cfg, inCfg := n.Config.Ports[k]
		r := configRow{Key: k, Value: base}
		switch e, ok := s.ports[k]; {
		case ok && e.del:
			r.State = stateStagedRemove
		case ok && inBase:
			r.Value, r.State = e.val, stateStagedChange
		case ok:
			r.Value, r.State = e.val, stateStagedAdd
		case !inBase && !n.Pending:
			continue
		case !inBase:
			r.Value, r.State = cfg, statePushed // pushed removal, old value
		case n.Pending && (!inCfg || cfg != base):
			r.State = statePushed
		}
		rows = append(rows, r)
	}
	slices.SortFunc(rows, func(a, b configRow) int {
		x, _ := strconv.Atoi(a.Key)
		y, _ := strconv.Atoi(b.Key)
		return x - y
	})
	return rows
}

func (s *staged) inventoryRows(n console.NodeView) []configRow {
	keys := map[string]bool{}
	for _, l := range [][]string{s.base.Inventory, n.Config.Inventory} {
		for _, p := range l {
			keys[p] = true
		}
	}
	for p := range s.inv {
		keys[p] = true
	}
	var rows []configRow
	for p := range keys {
		inBase := slices.Contains(s.base.Inventory, p)
		inCfg := slices.Contains(n.Config.Inventory, p)
		r := configRow{Key: p}
		switch e, ok := s.inv[p]; {
		case ok && e.del:
			r.State = stateStagedRemove
		case ok:
			r.State = stateStagedAdd
		case !inBase && !n.Pending:
			continue
		case !inBase, n.Pending && !inCfg:
			r.State = statePushed
		}
		rows = append(rows, r)
	}
	slices.SortFunc(rows, func(a, b configRow) int { return strings.Compare(a.Key, b.Key) })
	return rows
}
