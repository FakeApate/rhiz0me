package registry

import (
	"github.com/spf13/cobra"

	"github.com/fakeapate/rhiz0me/services/factory/builder"
)

// NewRootCommand assembles the registry CLI. `serve` runs the HTTP service; the
// `nodes` group and `doctor` are offline/testing tools that use the store and the
// builder in-process. The CLI is not meant to run alongside a live `serve` (it is a
// single writer to the trust DB and the node data root).
func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:          "registry",
		Short:        "Rhiz0me factory registry: node service and offline tooling",
		SilenceUsage: true, // a runtime error is not a usage error
	}
	root.AddCommand(serveCommand(), nodesCommand(), operatorsCommand(), doctorCommand())
	return root
}

// serveCommand runs the registry HTTP service from the environment config.
func serveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the registry HTTP service (the factory API)",
		RunE: func(*cobra.Command, []string) error {
			return runServe(LoadConfig())
		},
	}
}

// doctorCommand checks the node-build prerequisites (cargo, rustc, zig, cargo-zigbuild) and
// reports optional tools (objcopy) as advisories.
func doctorCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check that the node-build prerequisites are installed",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return builder.Doctor(cmd.OutOrStdout())
		},
	}
}
