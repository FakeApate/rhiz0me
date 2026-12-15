package regclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// watchHandler is a scripted WatchNodes Connect server: it streams a fixed slice of
// events, then (optionally) holds the stream open on block until ctx is cancelled so a
// test can exercise the live phase before a clean end.
type watchHandler struct {
	factoryv1connect.UnimplementedFactoryServiceHandler
	events []*factoryv1.NodeEvent
	block  chan struct{}
}

func (h *watchHandler) WatchNodes(ctx context.Context, _ *connect.Request[factoryv1.WatchNodesRequest], stream *connect.ServerStream[factoryv1.NodeEvent]) error {
	for _, ev := range h.events {
		if err := stream.Send(ev); err != nil {
			return err
		}
	}
	if h.block != nil {
		select {
		case <-h.block:
		case <-ctx.Done():
		}
	}
	return nil
}

func newWatchServer(t *testing.T, h factoryv1connect.FactoryServiceHandler) string {
	t.Helper()
	mux := http.NewServeMux()
	path, handler := factoryv1connect.NewFactoryServiceHandler(h)
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestWatchNodesConsumerMapsEvents verifies that the client maps each pushed NodeEvent
// to the internal kind + record, then closes the channel and yields a nil terminal error
// on a clean end of stream.
func TestWatchNodesConsumerMapsEvents(t *testing.T) {
	url := newWatchServer(t, &watchHandler{events: []*factoryv1.NodeEvent{
		{Kind: factoryv1.NodeEvent_KIND_ADDED, Record: nodeRecordToProto(rec("a", "aaaa.onion", "active"))},
		{Kind: factoryv1.NodeEvent_KIND_UPDATED, Record: nodeRecordToProto(rec("b", "bbbb.onion", "revoked"))},
	}})

	ch, wait, err := NewClient(url, http.DefaultClient).WatchNodes(context.Background())
	if err != nil {
		t.Fatalf("WatchNodes: %v", err)
	}
	var got []model.NodeEvent
	for ev := range ch {
		got = append(got, ev)
	}
	if err := wait(); err != nil {
		t.Fatalf("terminal error on clean end = %v, want nil", err)
	}

	if len(got) != 2 {
		t.Fatalf("got %d events, want 2", len(got))
	}
	if got[0].Kind != model.RosterAdded || string(got[0].Record.ID) != "a" {
		t.Errorf("event 0 = %+v, want RosterAdded for a", got[0])
	}
	if got[1].Kind != model.RosterUpdated || string(got[1].Record.ID) != "b" {
		t.Errorf("event 1 = %+v, want RosterUpdated for b", got[1])
	}
	if string(got[1].Record.Lifecycle) != "revoked" {
		t.Errorf("event 1 lifecycle = %q, want revoked", got[1].Record.Lifecycle)
	}
}

// TestWatchNodesConsumerUnimplemented verifies the terminal error preserves the
// Unimplemented code (an old factory), so the watch loop can stop instead of reconnecting.
func TestWatchNodesConsumerUnimplemented(t *testing.T) {
	// The bare Unimplemented handler returns Unimplemented for every RPC.
	url := newWatchServer(t, factoryv1connect.UnimplementedFactoryServiceHandler{})

	ch, wait, err := NewClient(url, http.DefaultClient).WatchNodes(context.Background())
	// The code may surface on the call or on the terminal error; accept either.
	if err == nil {
		for range ch {
		}
		err = wait()
	}
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("want CodeUnimplemented, got %v (code %v)", err, connect.CodeOf(err))
	}
}

// TestWatchNodesConsumerStopsOnContextCancel verifies the consumer exits when the caller
// cancels. The block handler sends no events, so it never flushes response headers and the
// WatchNodes call blocks until cancellation -- hence the call runs in the goroutine and
// cancel races it from the test goroutine, mirroring how Watch cancels mid-stream.
func TestWatchNodesConsumerStopsOnContextCancel(t *testing.T) {
	url := newWatchServer(t, &watchHandler{block: make(chan struct{})})
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		defer close(done)
		ch, wait, err := NewClient(url, http.DefaultClient).WatchNodes(ctx)
		if err != nil {
			return // cancelled before the stream opened
		}
		for range ch {
		}
		wait()
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("consumer did not stop after context cancel")
	}
}
