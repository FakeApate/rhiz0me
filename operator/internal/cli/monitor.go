package cli

import (
	"errors"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
)

func reachabilityStr(r monitorv1.Reachability) string {
	switch r {
	case monitorv1.Reachability_REACHABILITY_REACHABLE:
		return "reachable"
	case monitorv1.Reachability_REACHABILITY_UNREACHABLE:
		return "unreachable"
	default:
		return "unknown"
	}
}

// writeProtoJSON renders any proto message as indented JSON for --json output.
func writeProtoJSON(w io.Writer, m proto.Message) error {
	b, err := protojson.MarshalOptions{Indent: "  "}.Marshal(m)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}

func monitorCommand(opts *options) *cobra.Command {
	c := &cobra.Command{Use: "monitor", Short: "Estate views and node control (via the Monitor)"}
	c.AddCommand(
		monitorLs(opts), monitorInspect(opts), monitorStatus(opts), monitorWatch(opts),
		configCommand(opts), sysinfoCommand(opts), inventoryCommand(opts),
		eventsCommand(opts), buildsCommand(opts),
	)
	return c
}

func monitorLs(opts *options) *cobra.Command {
	return &cobra.Command{
		Use: "ls", Short: "List nodes with health", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			nodes, err := opts.monitorClient().ListNodes(cmd.Context())
			if err != nil {
				return monitorErr(err, opts.monitorAddr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				return writeProtoJSON(w, &monitorv1.ListNodesResponse{Nodes: nodes})
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tLIFECYCLE\tREACHABILITY\tRTT(ms)\tLAST-CHECKED")
			for _, n := range nodes {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n",
					n.GetRecord().GetId(), lifecycleStr(n.GetRecord()), reachabilityStr(n.GetReachability()),
					n.GetRttMs(), n.GetLastChecked())
			}
			return tw.Flush()
		},
	}
}

func monitorInspect(opts *options) *cobra.Command {
	return &cobra.Command{
		Use: "inspect <id>", Short: "Show one node's monitoring view", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			n, err := opts.monitorClient().GetNode(cmd.Context(), id)
			if err != nil {
				if errors.Is(err, client.ErrNotFound) {
					return fmt.Errorf("node %q not found", id)
				}
				return monitorErr(err, opts.monitorAddr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				return writeProtoJSON(w, n)
			}
			fmt.Fprintf(w, "id:           %s\n", n.GetRecord().GetId())
			fmt.Fprintf(w, "lifecycle:    %s\n", lifecycleStr(n.GetRecord()))
			fmt.Fprintf(w, "reachability: %s\n", reachabilityStr(n.GetReachability()))
			fmt.Fprintf(w, "rtt_ms:       %d\n", n.GetRttMs())
			fmt.Fprintf(w, "last_checked: %s\n", n.GetLastChecked())
			fmt.Fprintf(w, "onion:        %s\n", n.GetRecord().GetOnionUrl())
			fmt.Fprintf(w, "synced_at:    %s\n", n.GetSyncedAt())
			return nil
		},
	}
}

func monitorStatus(opts *options) *cobra.Command {
	return &cobra.Command{
		Use: "status", Short: "Factory-sync health", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := opts.monitorClient().SyncStatus(cmd.Context())
			if err != nil {
				return monitorErr(err, opts.monitorAddr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				return writeProtoJSON(w, st)
			}
			fmt.Fprintf(w, "factory_configured: %t\n", st.GetFactoryConfigured())
			fmt.Fprintf(w, "cursor:             %d\n", st.GetCursor())
			fmt.Fprintf(w, "last_synced_at:     %s\n", st.GetLastSyncedAt())
			if st.GetLastError() != "" {
				fmt.Fprintf(w, "last_error:         %s\n", st.GetLastError())
			}
			return nil
		},
	}
}

func eventsCommand(opts *options) *cobra.Command {
	var since int64
	var limit int32
	var follow bool
	c := &cobra.Command{
		Use: "events", Short: "Audit/event history (via the Monitor)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			events, _, err := opts.monitorClient().ListEvents(cmd.Context(), since, limit)
			if err != nil {
				return monitorErr(err, opts.monitorAddr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				if err := writeProtoJSON(w, &monitorv1.ListEventsResponse{Events: events}); err != nil {
					return err
				}
			} else {
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				fmt.Fprintln(tw, "ID\tTS\tSEVERITY\tTYPE\tNODE\tMESSAGE")
				for _, e := range events {
					fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n",
						e.GetId(), e.GetTs(), e.GetSeverity(), e.GetType(), e.GetNodeId(), e.GetMessage())
				}
				if err := tw.Flush(); err != nil {
					return err
				}
			}
			if follow {
				return followEvents(cmd, opts)
			}
			return nil
		},
	}
	c.Flags().Int64Var(&since, "since", 0, "only events with id greater than this")
	c.Flags().Int32Var(&limit, "limit", 0, "max events to return (0 = server default)")
	c.Flags().BoolVar(&follow, "follow", false, "after history, stream live events until interrupted")
	return c
}

func buildsCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use: "builds", Short: "Build history (via the Monitor)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			builds, err := opts.monitorClient().ListBuilds(cmd.Context())
			if err != nil {
				return monitorErr(err, opts.monitorAddr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				return writeProtoJSON(w, &monitorv1.ListBuildsResponse{Builds: builds})
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "JOB\tNODE\tSTATE\tSTARTED\tFINISHED")
			for _, b := range builds {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
					b.GetJobId(), b.GetNodeId(), b.GetState(), b.GetStartedAt(), b.GetFinishedAt())
			}
			return tw.Flush()
		},
	}
}
