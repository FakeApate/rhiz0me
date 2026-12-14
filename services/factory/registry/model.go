package registry

import (
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/build"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	istore "github.com/fakeapate/rhiz0me/services/factory/registry/internal/store"
)

// Node is the kernel DTO for a generated node. Aliased here so existing code in
// this package compiles without change after the store wall.
type Node = model.Node

// Store is the trust-DB persistence interface. Aliased here so existing code in
// this package compiles without change after the store wall.
type Store = istore.Store

// ErrNotFound is returned when a node does not exist.
var ErrNotFound = istore.ErrNotFound

// OpenStore opens the trust store named by dsn.
func OpenStore(dsn string) (Store, error) { return istore.OpenStore(dsn) }

// NewBuilderGenerator wires a node generator. Delegates to build.NewBuilderGenerator.
func NewBuilderGenerator(credgenBin, cargoManifest string) build.Generator {
	return build.NewBuilderGenerator(credgenBin, cargoManifest)
}

// NewJobManager wires the job manager. Delegates to build.NewJobManager.
func NewJobManager(gen build.Generator, st Store, dataRoot, authDir string) build.Jobs {
	return build.NewJobManager(gen, st, dataRoot, authDir)
}
