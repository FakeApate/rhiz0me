package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/tui"
)

// runCtx executes the root command with ctx + args, capturing combined output.
func runCtx(t *testing.T, ctx context.Context, args ...string) string {
	t.Helper()
	root := NewRootCommand()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(append([]string{}, args...)) // never nil, so cobra ignores os.Args
	_ = root.ExecuteContext(ctx)
	return buf.String()
}

func TestMonitorWatchJSON(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{{
				Record:       &factoryv1.ProvisioningRecord{Id: "n1", Lifecycle: factoryv1.Lifecycle_LIFECYCLE_ACTIVE},
				Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE,
			}}}, nil
		},
		WatchTelemetryFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
			<-ctx.Done() // stay connected; the seed already populated n1
			return ctx.Err()
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out := runCtx(t, ctx, "monitor", "watch", "--json", "--monitor-addr", addr)
	if !strings.Contains(out, "n1") || !strings.Contains(out, "reachable") {
		t.Fatalf("watch --json output missing node: %q", out)
	}
}

func TestEventsFollow(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		EventsFn: func(*monitorv1.ListEventsRequest) (*monitorv1.ListEventsResponse, error) {
			return &monitorv1.ListEventsResponse{}, nil // empty history
		},
		WatchEventsFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.Event]) error {
			_ = s.Send(&monitorv1.Event{Id: 1, Type: "node_revoked", Severity: "warn", Message: "revoked"})
			return nil // ends the stream -> command returns
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out := runCtx(t, ctx, "monitor", "events", "--follow", "--monitor-addr", addr)
	if !strings.Contains(out, "node_revoked") {
		t.Fatalf("events --follow output missing live event: %q", out)
	}
}

// TestRootNoArgsRunsTUI verifies that operatorctl with no arguments opens the TUI with a
// core and both clients wired.
func TestRootNoArgsRunsTUI(t *testing.T) {
	var got *tui.Deps
	orig := runTUI
	runTUI = func(_ context.Context, d tui.Deps) error { got = &d; return nil }
	origTTY := isInteractive
	isInteractive = func(io.Writer) bool { return true }
	t.Cleanup(func() { runTUI, isInteractive = orig, origTTY })

	runCtx(t, context.Background())
	if got == nil {
		t.Fatal("root command did not run the TUI")
	}
	if got.Core == nil || got.Monitor == nil || got.Factory == nil {
		t.Fatalf("TUI deps not wired: %+v", *got)
	}
}

// TestRootNoArgsNonTerminalPrintsHelp verifies that a piped no-argument run prints help
// instead of starting the TUI.
func TestRootNoArgsNonTerminalPrintsHelp(t *testing.T) {
	orig := runTUI
	runTUI = func(context.Context, tui.Deps) error { t.Fatal("TUI started on a non-terminal"); return nil }
	t.Cleanup(func() { runTUI = orig })

	if out := runCtx(t, context.Background()); !strings.Contains(out, "Usage:") {
		t.Fatalf("no help printed: %q", out)
	}
	if out := runCtx(t, context.Background(), "--json"); !strings.Contains(out, "Usage:") {
		t.Fatalf("--json: no help printed: %q", out)
	}
}
