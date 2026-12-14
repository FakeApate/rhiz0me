package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	hubpkg "github.com/fakeapate/rhiz0me/services/factory/registry/internal/hub"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	istore "github.com/fakeapate/rhiz0me/services/factory/registry/internal/store"
)

// newWatchClient wires a FactoryServer (with a NodeHub) to an httptest.Server and
// returns both the client and the hub, so a test can publish deltas and observe the
// resulting NodeEvent stream.
func newWatchClient(t *testing.T, store istore.Store, dataRoot string) (factoryv1connect.FactoryServiceClient, *hubpkg.Hub) {
	t.Helper()
	hub := hubpkg.NewNodeHub()
	svc := NewFactoryServer(store, nil, "", dataRoot).WithNodeHub(hub)
	mux := http.NewServeMux()
	path, h := factoryv1connect.NewFactoryServiceHandler(svc)
	mux.Handle(path, h)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return factoryv1connect.NewFactoryServiceClient(http.DefaultClient, ts.URL), hub
}

// TestWatchNodesUnimplementedWithoutHub verifies that a server with no NodeHub reports
// WatchNodes as Unimplemented, so a monitor falls back to its periodic ListNodes sync.
func TestWatchNodesUnimplementedWithoutHub(t *testing.T) {
	store := newMemStore(t)
	client := newConnectClient(t, store, nil, t.TempDir())

	stream, err := client.WatchNodes(context.Background(), connect.NewRequest(&factoryv1.WatchNodesRequest{}))
	if err != nil {
		assertUnimplemented(t, err)
		return
	}
	if stream.Receive() {
		t.Fatal("WatchNodes without a hub: expected no frames")
	}
	assertUnimplemented(t, stream.Err())
}

// TestWatchNodesStreamsAddedRecord verifies that a NodeAdded delta is fanned to a
// WatchNodes subscriber as a KIND_ADDED event carrying the node's composed record.
func TestWatchNodesStreamsAddedRecord(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")

	client, hub := newWatchClient(t, store, dataRoot)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// The server subscribes to the hub only once its handler is running, and the
	// stream yields no frame until the first publish lands. Run a background publisher
	// from before the call so a delta is waiting whenever the handler subscribes; the
	// repeats are harmless (dropped until subscribed, deduplicated by the monitor).
	stopPub := make(chan struct{})
	go func() {
		tk := time.NewTicker(20 * time.Millisecond)
		defer tk.Stop()
		for {
			hub.Publish(model.NodeDelta{Kind: model.NodeAdded, ID: "node-a"})
			select {
			case <-stopPub:
				return
			case <-tk.C:
			}
		}
	}()
	defer close(stopPub)

	stream, err := client.WatchNodes(ctx, connect.NewRequest(&factoryv1.WatchNodesRequest{}))
	if err != nil {
		t.Fatalf("WatchNodes: %v", err)
	}
	if !stream.Receive() {
		t.Fatalf("WatchNodes: expected a frame, got err %v", stream.Err())
	}
	ev := stream.Msg()
	if ev.GetKind() != factoryv1.NodeEvent_KIND_ADDED {
		t.Errorf("kind = %v, want KIND_ADDED", ev.GetKind())
	}
	if ev.GetRecord().GetId() != "node-a" {
		t.Errorf("record id = %q, want node-a", ev.GetRecord().GetId())
	}
	if ev.GetRecord().GetOnionUrl() != "aaaa.onion" {
		t.Errorf("onion_url = %q, want aaaa.onion (record must be composed from the manifest)", ev.GetRecord().GetOnionUrl())
	}
}

// TestDeleteNodePublishesUpdated verifies that revoking a node publishes a NodeUpdated
// delta (rhiz0me soft-revokes: the record is kept, its lifecycle flips to revoked).
func TestDeleteNodePublishesUpdated(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")

	hub := hubpkg.NewNodeHub()
	sub := hub.Subscribe()
	defer hub.Unsubscribe(sub)
	svc := NewFactoryServer(store, nil, "", dataRoot).WithNodeHub(hub)

	_, err := svc.DeleteNode(context.Background(), connect.NewRequest(&factoryv1.DeleteNodeRequest{Id: "node-a"}))
	if err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	select {
	case d := <-sub:
		if d.Kind != model.NodeUpdated || d.ID != "node-a" {
			t.Fatalf("delta = %+v, want NodeUpdated for node-a", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no NodeUpdated delta published after revoke")
	}
}

// TestDeleteNodeNoPublishWhenMissing verifies that revoking an unknown node (NotFound)
// publishes nothing.
func TestDeleteNodeNoPublishWhenMissing(t *testing.T) {
	store := newMemStore(t)
	hub := hubpkg.NewNodeHub()
	sub := hub.Subscribe()
	defer hub.Unsubscribe(sub)
	svc := NewFactoryServer(store, nil, "", t.TempDir()).WithNodeHub(hub)

	_, err := svc.DeleteNode(context.Background(), connect.NewRequest(&factoryv1.DeleteNodeRequest{Id: "ghost"}))
	if err == nil {
		t.Fatal("DeleteNode of an unknown id: expected NotFound, got nil")
	}
	select {
	case d := <-sub:
		t.Fatalf("a failed revoke must not publish, got %+v", d)
	case <-time.After(100 * time.Millisecond):
	}
}

func assertUnimplemented(t *testing.T, err error) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeUnimplemented {
		t.Fatalf("want CodeUnimplemented, got %v", err)
	}
}
