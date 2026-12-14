package main

// Entrypoint for the registry binary: a cobra CLI. `registry serve` runs the
// factory's HTTP service; the `registry nodes` subcommands and `registry doctor`
// are offline/testing tools that drive the store and builder in-process.
import (
	"os"

	"github.com/fakeapate/rhiz0me/services/factory/registry"
)

func main() {
	if err := registry.NewRootCommand().Execute(); err != nil {
		os.Exit(1) // cobra already printed the error (SilenceUsage suppresses the usage dump)
	}
}
