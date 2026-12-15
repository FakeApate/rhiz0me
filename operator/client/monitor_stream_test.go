package client

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

func TestWatchTelemetryChannel(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		WatchTelemetryFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
			_ = s.Send(&monitorv1.WatchTelemetryResponse{Kind: &monitorv1.WatchTelemetryResponse_Sample{
				Sample: &monitorv1.TelemetrySample{Id: "n1", Reachability: monitorv1.Reachability_REACHABILITY_REACHABLE},
			}})
			return nil // closes the stream
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch, _, err := NewMonitor(addr, mtlstest.ID).WatchTelemetry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	frame, ok := <-ch
	if !ok || frame.GetSample().GetId() != "n1" {
		t.Fatalf("frame = %+v ok=%v", frame, ok)
	}
	if _, open := <-ch; open {
		t.Fatal("channel should close after the stream ends")
	}
}

func TestWatchEventsChannel(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		WatchEventsFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.Event]) error {
			_ = s.Send(&monitorv1.Event{Id: 1, Type: "node_revoked"})
			return nil
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch, _, err := NewMonitor(addr, mtlstest.ID).WatchEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ev, ok := <-ch
	if !ok || ev.GetType() != "node_revoked" {
		t.Fatalf("ev = %+v ok=%v", ev, ok)
	}
}

// WatchRoster has no reconnect of its own: it delivers frames, closes the channel when the
// stream ends, and reports the terminal error through wait. Reconnecting is the caller's
// job, driven by StreamFatal.
func TestWatchRosterDeliversFramesThenSurfacesStreamError(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{
		WatchRosterFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchRosterResponse]) error {
			_ = s.Send(&monitorv1.WatchRosterResponse{})
			return connect.NewError(connect.CodeUnavailable, errors.New("restarting"))
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch, wait, err := NewMonitor(addr, mtlstest.ID).WatchRoster(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := <-ch; !ok {
		t.Fatal("expected one frame before the error")
	}
	if _, open := <-ch; open {
		t.Fatal("channel should close when the stream errors")
	}
	werr := wait()
	if werr == nil {
		t.Fatal("wait = nil, want the stream error")
	}
	if StreamFatal(werr) {
		t.Fatalf("Unavailable must stay retryable, got fatal: %v", werr)
	}
}

func TestWatchRosterUnimplementedIsFatal(t *testing.T) {
	addr := monitortest.Start(t, &monitortest.Fake{}) // WatchRosterFn unset -> Unimplemented
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch, wait, err := NewMonitor(addr, mtlstest.ID).WatchRoster(ctx)
	if err != nil {
		if !StreamFatal(err) {
			t.Fatalf("open err = %v, want fatal", err)
		}
		return
	}
	for range ch {
	}
	if werr := wait(); !StreamFatal(werr) {
		t.Fatalf("wait = %v, want fatal (Unimplemented)", werr)
	}
}
