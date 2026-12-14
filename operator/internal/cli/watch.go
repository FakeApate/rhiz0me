package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/fakeapate/rhiz0me/operator/console"
	"github.com/fakeapate/rhiz0me/operator/internal/tui"
)

// runTUI opens the operator TUI; tests swap it.
var runTUI = tui.Run

// tuiDeps builds the core and clients the TUI drives, from the resolved flags.
func (o *options) tuiDeps() tui.Deps {
	mc := o.monitorClient()
	core := console.New(mc,
		console.WithRetryBackoff(o.cfg.RetryBackoff),
		console.WithEventCap(o.cfg.EventCap))
	return tui.Deps{Core: core, Monitor: mc, Factory: o.client()}
}

// openTUI runs the TUI until the user quits or the process is interrupted.
func openTUI(cmd *cobra.Command, opts *options) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	return runTUI(ctx, opts.tuiDeps())
}

// monitorWatch opens the TUI on a terminal, or writes line-delimited JSON snapshots
// when piped or with --json.
func monitorWatch(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "watch",
		Short: "Open the operator TUI (--json for a snapshot stream)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !opts.json && isInteractive(cmd.OutOrStdout()) {
				return openTUI(cmd, opts)
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			return watchJSON(ctx, opts.tuiDeps().Core, cmd.OutOrStdout())
		},
	}
}

// watchJSON runs the core and writes one JSON snapshot per change until ctx ends.
func watchJSON(ctx context.Context, core *console.Core, w io.Writer) error {
	go core.Run(ctx)
	enc := json.NewEncoder(w)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-core.Updates():
			if err := enc.Encode(core.Snapshot()); err != nil {
				return err
			}
		}
	}
}

// followEvents prints history (already done by the caller) then tails live events.
func followEvents(cmd *cobra.Command, opts *options) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	ch, waitErr, err := opts.monitorClient().WatchEvents(ctx)
	if err != nil {
		return monitorErr(err, opts.monitorAddr)
	}
	w := cmd.OutOrStdout()
	for ev := range ch {
		if opts.json {
			if err := writeProtoJSON(w, ev); err != nil {
				return err
			}
			continue
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n",
			ev.GetId(), ev.GetTs(), ev.GetSeverity(), ev.GetType(), ev.GetNodeId(), ev.GetMessage())
	}
	if e := waitErr(); e != nil {
		return monitorErr(e, opts.monitorAddr)
	}
	return nil
}

// isInteractive reports whether w is a terminal (so the TUI is appropriate); tests swap it.
var isInteractive = func(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}
