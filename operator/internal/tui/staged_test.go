package tui

import (
	"maps"
	"slices"
	"testing"

	"github.com/fakeapate/rhiz0me/operator/console"
)

func port(t *testing.T, rows []configRow, key string) configRow {
	t.Helper()
	for _, r := range rows {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no row %q in %v", key, rows)
	return configRow{}
}

func TestStagedBase(t *testing.T) {
	n := console.NodeView{Config: console.ConfigView{Ports: map[string]string{"1": "a:1"}}}
	if _, ok := newStaged(n).base.Ports["1"]; !ok {
		t.Fatal("base should be Config")
	}
	n.Desired = console.ConfigView{Ports: map[string]string{"2": "a:2"}}
	if _, ok := newStaged(n).base.Ports["2"]; !ok {
		t.Fatal("base should be Desired")
	}
	n.Desired = console.ConfigView{}
	n.Pending = true
	if len(newStaged(n).base.Ports) != 0 {
		t.Fatal("pending with empty Desired should use Desired")
	}
}

func TestStagedPorts(t *testing.T) {
	var n console.NodeView
	s := newStaged(n)
	if err := s.setPort("8080", "127.0.0.1:3000", 80); err != nil {
		t.Fatal(err)
	}
	if r := port(t, s.portRows(n), "8080"); r.State != stateStagedAdd {
		t.Fatalf("state %q", r.State)
	}
	if s.result().Ports["8080"] != "127.0.0.1:3000" || s.count() != 1 {
		t.Fatalf("result %v count %d", s.result(), s.count())
	}
	if err := s.setPort("9", "bad", 80); err == nil || s.count() != 1 {
		t.Fatalf("invalid target: err %v count %d", err, s.count())
	}
	if err := s.setPort("80", "a:1", 80); err == nil {
		t.Fatal("mgmt port accepted")
	}
	s.undoPort("8080")
	if s.count() != 0 || len(s.portRows(n)) != 0 {
		t.Fatal("undo should clear the add")
	}

	n = console.NodeView{Config: console.ConfigView{Ports: map[string]string{"8080": "a:1", "9090": "a:2"}}}
	s = newStaged(n)
	_ = s.setPort("8080", "a:9", 80)
	if r := port(t, s.portRows(n), "8080"); r.State != stateStagedChange || r.Value != "a:9" {
		t.Fatalf("change row %v", r)
	}
	s.removePort("9090")
	if r := port(t, s.portRows(n), "9090"); r.State != stateStagedRemove {
		t.Fatalf("remove row %v", r)
	}
	if _, ok := s.result().Ports["9090"]; ok || s.count() != 2 {
		t.Fatalf("result %v count %d", s.result(), s.count())
	}
	s.undoPort("8080")
	if r := port(t, s.portRows(n), "8080"); r.State != stateApplied || r.Value != "a:1" {
		t.Fatalf("undo row %v", r)
	}
	s.undoAll()
	if s.count() != 0 {
		t.Fatal("undoAll")
	}
	// Setting the base value again stages nothing.
	_ = s.setPort("8080", "a:1", 80)
	if s.count() != 0 {
		t.Fatal("no-op set was staged")
	}
}

func TestStagedPushedPorts(t *testing.T) {
	n := console.NodeView{
		Pending: true,
		Config:  console.ConfigView{Ports: map[string]string{"1": "a:1", "2": "a:2", "3": "a:3"}},
		Desired: console.ConfigView{Ports: map[string]string{"1": "a:1", "2": "a:9", "4": "a:4"}},
	}
	rows := newStaged(n).portRows(n)
	for key, want := range map[string]configRow{
		"1": {"1", "a:1", stateApplied},
		"2": {"2", "a:9", statePushed},
		"3": {"3", "a:3", statePushed},
		"4": {"4", "a:4", statePushed},
	} {
		if got := port(t, rows, key); got != want {
			t.Errorf("row %s = %v, want %v", key, got, want)
		}
	}
}

func TestStagedInventory(t *testing.T) {
	n := console.NodeView{Config: console.ConfigView{Inventory: []string{"/a", "/b"}}}
	s := newStaged(n)
	if err := s.addInventory("/a"); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err := s.addInventory(" "); err == nil {
		t.Fatal("blank accepted")
	}
	if err := s.addInventory("/c"); err != nil {
		t.Fatal(err)
	}
	s.removeInventory("/a")
	if got := s.result().Inventory; !slices.Equal(got, []string{"/b", "/c"}) {
		t.Fatalf("result %v", got)
	}
	rows := s.inventoryRows(n)
	if port(t, rows, "/c").State != stateStagedAdd || port(t, rows, "/a").State != stateStagedRemove || port(t, rows, "/b").State != stateApplied {
		t.Fatalf("rows %v", rows)
	}
	if s.count() != 2 {
		t.Fatalf("count %d", s.count())
	}
	s.undoInventory("/a")
	s.undoInventory("/c")
	if s.count() != 0 {
		t.Fatal("undo")
	}

	p := console.NodeView{
		Pending: true,
		Config:  console.ConfigView{Inventory: []string{"/old", "/keep"}},
		Desired: console.ConfigView{Inventory: []string{"/keep", "/new"}},
	}
	rows = newStaged(p).inventoryRows(p)
	if port(t, rows, "/old").State != statePushed || port(t, rows, "/new").State != statePushed || port(t, rows, "/keep").State != stateApplied {
		t.Fatalf("pushed rows %v", rows)
	}
}

func TestResultKeepsDesiredOnlyKeys(t *testing.T) {
	n := console.NodeView{
		Pending: true,
		Config:  console.ConfigView{Ports: map[string]string{"22": "h:22"}, Inventory: []string{"/old"}},
		Desired: console.ConfigView{Ports: map[string]string{"22": "h:22", "80": "h:80"}, Inventory: []string{"/old", "/desired"}},
	}
	s := newStaged(n)
	got := s.result()
	if !maps.Equal(got.Ports, n.Desired.Ports) || !slices.Equal(got.Inventory, n.Desired.Inventory) {
		t.Fatalf("unedited result %v differs from desired %v", got, n.Desired)
	}
	if err := s.setPort("8080", "h:1", 81); err != nil {
		t.Fatal(err)
	}
	if err := s.addInventory("/new"); err != nil {
		t.Fatal(err)
	}
	got = s.result()
	if got.Ports["80"] != "h:80" || !slices.Contains(got.Inventory, "/desired") {
		t.Fatalf("desired-only keys lost after an unrelated edit: %v", got)
	}
}
