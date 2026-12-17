package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/gen/monitor/v1/monitorv1connect"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// newStreamClient wires a MonitorServer to an httptest server and returns a client.
// Plain HTTP/1.1 with the Connect protocol handles server-streaming fine (this is
// exactly what the factory WatchJob tests do); no h2c/HTTP2 is needed.
func newStreamClient(t *testing.T, srv *MonitorServer) monitorv1connect.MonitorServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	path, h := monitorv1connect.NewMonitorServiceHandler(srv)
	mux.Handle(path, h)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return monitorv1connect.NewMonitorServiceClient(http.DefaultClient, ts.URL)
}

func TestWatchTelemetrySnapshotThenSample(t *testing.T) {
	s := openTestStore(t)
	tel := hub.NewHub()
	events := hub.NewEventHub()
	snap := func() []hub.TelemetryEvent {
		return []hub.TelemetryEvent{{ID: "n1", Reachability: "reachable", RTTMs: 10, CheckedAt: "t0"}}
	}
	srv := NewMonitorServer(s, true).WithStreams(tel, snap, events)
	client := newStreamClient(t, srv)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := client.WatchTelemetry(ctx, connect.NewRequest(&monitorv1.WatchTelemetryRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if !stream.Receive() {
		t.Fatalf("no snapshot frame: %v", stream.Err())
	}
	got := stream.Msg().GetSnapshot()
	if got == nil || len(got.GetSamples()) != 1 || got.GetSamples()[0].GetId() != "n1" {
		t.Fatalf("snapshot = %+v", stream.Msg())
	}
	tel.Publish(hub.TelemetryEvent{ID: "n1", Reachability: "unreachable", CheckedAt: "t1"})
	if !stream.Receive() {
		t.Fatalf("no sample frame: %v", stream.Err())
	}
	smp := stream.Msg().GetSample()
	if smp == nil || smp.GetReachability() != monitorv1.Reachability_REACHABILITY_UNREACHABLE {
		t.Fatalf("sample = %+v", stream.Msg())
	}
}

func TestWatchEventsDelivers(t *testing.T) {
	s := openTestStore(t)
	events := hub.NewEventHub()
	srv := NewMonitorServer(s, true).WithStreams(hub.NewHub(), nil, events)
	client := newStreamClient(t, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Connect server-streaming only sends HTTP response headers on the first
	// stream.Send, so client.WatchEvents blocks in its HTTP round-trip until the
	// server sends a frame. The handler subscribes at some point after the call, so
	// publish until an event reaches it and the call returns.
	streamCh := make(chan *connect.ServerStreamForClient[monitorv1.Event], 1)
	errCh := make(chan error, 1)
	go func() {
		st, err := client.WatchEvents(ctx, connect.NewRequest(&monitorv1.WatchEventsRequest{}))
		errCh <- err
		if err == nil {
			streamCh <- st
		}
	}()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for waiting := true; waiting; {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatal(err)
			}
			waiting = false
		case <-tick.C:
			events.Publish(model.Event{ID: 1, Type: "node_revoked", NodeID: "n1", Severity: "warn", Message: "revoked"})
		}
	}
	stream := <-streamCh

	if !stream.Receive() {
		t.Fatalf("no event frame: %v", stream.Err())
	}
	if stream.Msg().GetType() != "node_revoked" {
		t.Fatalf("event = %+v", stream.Msg())
	}
}

func TestWatchTelemetryUnconfiguredIsUnimplemented(t *testing.T) {
	client := newStreamClient(t, NewMonitorServer(openTestStore(t), true))
	stream, err := client.WatchTelemetry(context.Background(), connect.NewRequest(&monitorv1.WatchTelemetryRequest{}))
	if err == nil {
		if stream.Receive() {
			t.Fatal("expected no frames")
		}
		err = stream.Err()
	}
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeUnimplemented {
		t.Fatalf("want CodeUnimplemented, got %v", err)
	}
}
