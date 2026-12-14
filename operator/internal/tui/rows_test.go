package tui

import (
	"slices"
	"testing"
	"time"

	"charm.land/bubbles/v2/table"
	"github.com/fakeapate/rhiz0me/operator/console"
)

func ids(ns []console.NodeView) []string {
	var out []string
	for _, n := range ns {
		out = append(out, n.ID)
	}
	return out
}

func TestSortNodes(t *testing.T) {
	got := ids(sortNodes([]console.NodeView{
		{ID: "b", Lifecycle: "active"}, {ID: "a", Lifecycle: "revoked"}, {ID: "c", Lifecycle: "active"},
	}))
	if want := []string{"b", "c", "a"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFilterNodes(t *testing.T) {
	ns := []console.NodeView{{ID: "abc", OnionURL: "http://XYZ.onion"}, {ID: "def", OnionURL: "http://q.onion"}}
	if got := ids(filterNodes(ns, "xyz")); !slices.Equal(got, []string{"abc"}) {
		t.Fatalf("onion match: %v", got)
	}
	if got := ids(filterNodes(ns, "DE")); !slices.Equal(got, []string{"def"}) {
		t.Fatalf("id match: %v", got)
	}
	if got := filterNodes(ns, ""); len(got) != 2 {
		t.Fatalf("empty query: %v", got)
	}
}

func TestNodeRow(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)
	n := console.NodeView{ID: "0123456789", Lifecycle: "active", Reachability: "unreachable", RTTMs: 5, LastChecked: "2026-01-01T00:05:00Z"}
	got := nodeRowAt(n, now)
	if want := []string{"✕", "01234567", "active", "-", "5m ago"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	n.Reachability, n.LastChecked = "reachable", ""
	if got := nodeRowAt(n, now); got[0] != "●" || got[3] != "5 ms" || got[4] != "-" {
		t.Fatalf("reachable row: %v", got)
	}
	if g := glyph(console.NodeView{Lifecycle: "revoked", Reachability: "reachable"}); g != "◌" {
		t.Fatalf("revoked glyph %q", g)
	}
	if g := glyph(console.NodeView{Lifecycle: "active"}); g != "?" {
		t.Fatalf("unknown glyph %q", g)
	}
}

func TestStyleRowColorsOnlyDot(t *testing.T) {
	cells := []string{"●", "n1", "active", "12ms", "3s"}
	got := styleRow(console.NodeView{ID: "n1", Reachability: "unreachable"}, slices.Clone(cells))
	if got[0] == cells[0] {
		t.Fatal("dot not coloured")
	}
	if !slices.Equal(got[1:], table.Row(cells[1:])) {
		t.Fatalf("cells after the dot styled: %q", got[1:])
	}
}
