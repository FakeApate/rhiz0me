package build

// The registry drives node builds in-process via the builder package: the registry
// and the build toolchain ship in the same container, so this is a direct function
// call, not a subprocess. The builder returns the manifest digest as the trust
// anchor, so the registry never reads the artifacts back to verify a build.

import (
	"context"
	"io"
	"os"

	"github.com/fakeapate/rhiz0me/services/factory/builder"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
)

// Generator produces a new node under outputDir/<id>/ and returns its record.
// Build progress is streamed to logw. debug selects the observable build profile
// over the hardened release; arch selects the target architecture (empty -> the
// default).
type Generator interface {
	Generate(ctx context.Context, outputDir, id string, debug bool, arch, platform string, logw io.Writer) (model.Node, error)
}

// builderGenerator builds nodes by calling builder.Build directly. Builds must
// run one at a time (the node crate shares one cargo target dir); the jobManager
// serializes them (see jobs.go).
type builderGenerator struct {
	credgenBin    string // credgen executable
	cargoManifest string // node Cargo.toml
}

// NewBuilderGenerator wires a generator to the inputs it needs.
func NewBuilderGenerator(credgenBin, cargoManifest string) Generator {
	return &builderGenerator{
		credgenBin:    credgenBin,
		cargoManifest: cargoManifest,
	}
}

func (g *builderGenerator) Generate(ctx context.Context, outputDir, id string, debug bool, arch, platform string, logw io.Writer) (model.Node, error) {
	// Tee build progress to the registry's own stdout while streaming it to the
	// job's live log.
	res, err := builder.Build(ctx, io.MultiWriter(os.Stdout, logw), builder.Options{
		CredgenExe:    g.credgenBin,
		CargoManifest: g.cargoManifest,
		OutputDir:     outputDir,
		ID:            id,
		Debug:         debug,
		Arch:          arch,
		Platform:      platform,
	})
	if err != nil {
		return model.Node{}, err
	}
	return model.Node{ID: res.ID, ManifestSHA256: res.ManifestSHA256}, nil
}
