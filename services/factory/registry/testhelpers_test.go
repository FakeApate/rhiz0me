package registry

import (
	"testing"
)

// openMemStore opens an in-memory SQLite store for a test.
// Used by nodes_test.go.
func openMemStore(t *testing.T) Store {
	t.Helper()
	store, err := OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}
