package cli

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/console"
)

func configCommand(opts *options) *cobra.Command {
	c := &cobra.Command{Use: "config", Short: "Inspect and change a node's runtime config (via the Monitor)"}
	c.AddCommand(configShow(opts), configSet(opts))
	return c
}

func configShow(opts *options) *cobra.Command {
	var live bool
	c := &cobra.Command{
		Use: "show <id>", Short: "Show a node's config (cached, or --live over Tor)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			w := cmd.OutOrStdout()
			if live {
				cfg, err := opts.monitorClient().GetConfig(cmd.Context(), id)
				if err != nil {
					return nodeCtlErr(err, id, opts.monitorAddr)
				}
				if opts.json {
					return writeProtoJSON(w, &monitorv1.GetConfigResponse{Config: cfg})
				}
				printConfig(w, "config (live)", cfg)
				return nil
			}
			n, err := opts.monitorClient().GetNode(cmd.Context(), id)
			if err != nil {
				return nodeCtlErr(err, id, opts.monitorAddr)
			}
			if opts.json {
				return writeProtoJSON(w, n)
			}
			printConfig(w, "config", n.GetConfig())
			printConfig(w, "desired", n.GetDesired())
			fmt.Fprintf(w, "pending:      %t\n", n.GetPending())
			if n.GetConfigError() != "" {
				fmt.Fprintf(w, "config_error: %s\n", n.GetConfigError())
			}
			return nil
		},
	}
	c.Flags().BoolVar(&live, "live", false, "fetch the node's current config fresh over Tor")
	return c
}

func configSet(opts *options) *cobra.Command {
	var ports []string
	var clear bool
	c := &cobra.Command{
		Use: "set <id>", Short: "Replace a node's desired config (full replace)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if !clear && len(ports) == 0 {
				return fmt.Errorf("specify at least one --port, or --clear to empty the config")
			}
			if clear && len(ports) > 0 {
				return fmt.Errorf("--clear empties the config; do not combine it with --port")
			}
			cfg := &monitorv1.NodeConfig{Ports: map[string]string{}}
			for _, p := range ports {
				k, v, ok := strings.Cut(p, "=")
				if !ok {
					return fmt.Errorf("invalid --port %q: want vport=host:port", p)
				}
				// Best-effort local guard for the common case (the management port
				// defaults to 80); the monitor is the real authority and rejects the
				// node's actual mgmt port with CodeInvalidArgument regardless.
				if k == "80" {
					return fmt.Errorf("port 80 is reserved for node management and cannot be routed")
				}
				cfg.Ports[k] = v
			}
			applied, pending, err := opts.monitorClient().PushConfig(cmd.Context(), id, cfg)
			if err != nil {
				return nodeCtlErr(err, id, opts.monitorAddr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				return writeProtoJSON(w, &monitorv1.PushConfigResponse{Config: applied, Pending: pending})
			}
			if pending {
				fmt.Fprintf(w, "pending (node offline; intent saved, the prober will apply it)\n")
			} else {
				fmt.Fprintf(w, "applied\n")
			}
			printConfig(w, "config", applied)
			return nil
		},
	}
	c.Flags().StringArrayVar(&ports, "port", nil, "onion vport=host:port route (repeatable)")
	c.Flags().BoolVar(&clear, "clear", false, "empty the config (clear all routes)")
	return c
}

func sysinfoCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use: "sysinfo <id>", Short: "Read a node's host stats live over Tor", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			resp, err := opts.monitorClient().GetSysInfo(cmd.Context(), id)
			if err != nil {
				return nodeCtlErr(err, id, opts.monitorAddr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				return writeProtoJSON(w, resp)
			}
			return printFacts(w, console.SysInfoFacts(resp.GetSysinfo()))
		},
	}
}

func inventoryCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use: "inventory <id>", Short: "Read a node's hardware inventory live over Tor", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			resp, err := opts.monitorClient().GetInventory(cmd.Context(), id)
			if err != nil {
				return nodeCtlErr(err, id, opts.monitorAddr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				return writeProtoJSON(w, resp)
			}
			return printFacts(w, console.InventoryFacts(resp.GetInventory()))
		},
	}
}

func printFacts(w io.Writer, facts []console.Fact) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, f := range facts {
		fmt.Fprintf(tw, "%s\t%s\n", f.Label, f.Value)
	}
	return tw.Flush()
}

// printConfig renders a NodeConfig's ports, or "(none)".
func printConfig(w io.Writer, label string, c *monitorv1.NodeConfig) {
	if len(c.GetPorts()) == 0 {
		fmt.Fprintf(w, "%s:       (none)\n", label)
		return
	}
	fmt.Fprintf(w, "%s:\n", label)
	keys := make([]string, 0, len(c.GetPorts()))
	for k := range c.GetPorts() {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "  port %s -> %s\n", k, c.GetPorts()[k])
	}
}

// nodeCtlErr renders a control error: ErrNotFound names the id; a transport failure
// is "monitor unreachable"; a node-level error (Unavailable/FailedPrecondition/
// InvalidArgument from the control RPC) prints the server's message verbatim
// ("node unreachable over Tor", "node rejected config: …") rather than a generic prefix.
func nodeCtlErr(err error, id, addr string) error {
	switch {
	case errors.Is(err, client.ErrNotFound):
		return fmt.Errorf("node %q not found", id)
	case errors.Is(err, client.ErrMonitorUnreachable):
		return fmt.Errorf("monitor unreachable at %s", addr)
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		return errors.New(ce.Message())
	}
	return err
}
