package registry

import (
	"sort"
	"testing"
)

func TestRootCommandHasSubcommands(t *testing.T) {
	root := NewRootCommand()
	var names []string
	for _, c := range root.Commands() {
		names = append(names, c.Name())
	}
	sort.Strings(names)
	want := map[string]bool{"serve": true, "nodes": true, "doctor": true}
	for _, n := range names {
		delete(want, n)
	}
	if len(want) != 0 {
		t.Fatalf("root missing subcommands %v; have %v", want, names)
	}
}
