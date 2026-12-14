// Package cli assembles the operatorctl command tree.
package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/internal/config"
	"github.com/fakeapate/rhiz0me/operator/internal/identity"
)

// options holds the persistent flags shared by every subcommand, plus the resolved
// operator config so the connection-robustness knobs can be threaded into the clients.
type options struct {
	addr        string
	monitorAddr string
	json        bool
	cfg         config.Config
	id          identity.Identity
}

// loadIdentity is a variable so tests can supply an identity without compiling one in.
var loadIdentity = identity.Load

func (o *options) client() *client.Client {
	return client.New(o.addr, o.id,
		client.WithStreamBuffer(o.cfg.StreamBuffer),
		client.WithTimeout(o.cfg.RPCTimeout))
}

func (o *options) monitorClient() *client.MonitorClient {
	return client.NewMonitor(o.monitorAddr, o.id,
		client.WithStreamBuffer(o.cfg.StreamBuffer),
		client.WithTimeout(o.cfg.RPCTimeout))
}

// NewRootCommand builds the operatorctl CLI: a remote client of the factory.v1 and
// monitor.v1 Connect APIs over the WireGuard tunnel. Flag defaults come from the resolved
// config (built-in defaults < config file < environment), so the full precedence is an
// explicit flag, then env, then the config file, then the built-in default.
func NewRootCommand() *cobra.Command {
	cfg := config.Load()
	opts := &options{cfg: cfg}
	root := &cobra.Command{
		Use:          "operatorctl",
		Short:        "Rhiz0me operator: command and control for the Factory and Monitor",
		SilenceUsage: true, // a runtime error is not a usage error
		Args:         cobra.NoArgs,
		// Runs for every subcommand and the bare TUI path before any client is built.
		PersistentPreRunE: func(*cobra.Command, []string) error {
			c := opts.cfg
			c.FactoryAddr, c.MonitorAddr = opts.addr, opts.monitorAddr
			if err := c.Validate(); err != nil {
				return err
			}
			id, err := loadIdentity()
			opts.id = id
			return err
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.json || !isInteractive(cmd.OutOrStdout()) {
				return cmd.Help()
			}
			return openTUI(cmd, opts)
		},
	}
	root.PersistentFlags().StringVar(&opts.addr, "addr", cfg.FactoryAddr, "factory Connect address")
	root.PersistentFlags().BoolVar(&opts.json, "json", false, "machine-readable JSON output")
	root.PersistentFlags().StringVar(&opts.monitorAddr, "monitor-addr", cfg.MonitorAddr,
		"monitor Connect address")
	root.AddCommand(nodesCommand(opts), monitorCommand(opts))
	return root
}

// monitorErr renders a non-NotFound monitor error (NotFound is handled per-command).
func monitorErr(err error, addr string) error {
	if errors.Is(err, client.ErrMonitorUnreachable) {
		return fmt.Errorf("monitor unreachable at %s", addr)
	}
	return fmt.Errorf("monitor error: %w", err)
}

// factoryErr renders a non-NotFound client error for the user (NotFound is handled
// per-command so it can name the id).
func factoryErr(err error, addr string) error {
	if isUnreachable(err) {
		return fmt.Errorf("factory unreachable at %s", addr)
	}
	return fmt.Errorf("factory error: %w", err)
}
