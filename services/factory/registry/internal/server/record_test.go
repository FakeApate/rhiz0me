package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/services/factory/builder"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/build"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	istore "github.com/fakeapate/rhiz0me/services/factory/registry/internal/store"
)

// seedRecordNode lays out an intact node folder whose manifest carries the full
// provenance the seam serves (onion + timestamp), records it, and returns its id.
func seedRecordNode(t *testing.T, store istore.Store, dataRoot, id, onion string) {
	t.Helper()
	dir := filepath.Join(dataRoot, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	binPath := filepath.Join(dir, builder.NodeFileName)
	if err := os.WriteFile(binPath, []byte("binary-"+id), 0o755); err != nil {
		t.Fatal(err)
	}
	binSum, err := builder.SHA256File(binPath)
	if err != nil {
		t.Fatal(err)
	}

	manifestPath := filepath.Join(dir, builder.ManifestFileName)
	body := fmt.Sprintf(
		`{"schema_version":%d,"id":%q,"timestamp":"2026-06-01T12:00:00Z","onion_url":%q,"binary_sha256":%q}`,
		builder.ManifestSchemaVersion, id, onion, binSum)
	if err := os.WriteFile(manifestPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	manifestSum, err := builder.SHA256File(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(context.Background(), model.Node{ID: id, ManifestSHA256: manifestSum}); err != nil {
		t.Fatal(err)
	}
}

// newConnectClient wires a FactoryServer to an httptest.Server and returns a client.
func newConnectClient(t *testing.T, store istore.Store, jobs build.Jobs, dataRoot string) factoryv1connect.FactoryServiceClient {
	t.Helper()
	svc := NewFactoryServer(store, jobs, "", dataRoot)
	mux := http.NewServeMux()
	path, h := factoryv1connect.NewFactoryServiceHandler(svc)
	mux.Handle(path, h)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return factoryv1connect.NewFactoryServiceClient(http.DefaultClient, ts.URL)
}

// TestRecordProtoMapsManifestFields verifies that record() maps onion URL, control
// path, lifecycle, and the contract version into the proto message correctly.
func TestRecordProtoMapsManifestFields(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")

	client := newConnectClient(t, store, nil, dataRoot)
	resp, err := client.GetNode(context.Background(), connect.NewRequest(&factoryv1.GetNodeRequest{Id: "node-a"}))
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	rec := resp.Msg.GetNode()
	if rec.GetOnionUrl() != "aaaa.onion" {
		t.Errorf("onion_url = %q, want aaaa.onion", rec.GetOnionUrl())
	}
	if rec.GetControlPath() != "/node-a" {
		t.Errorf("control_path = %q, want /node-a", rec.GetControlPath())
	}
	if rec.GetLifecycle() != factoryv1.Lifecycle_LIFECYCLE_ACTIVE {
		t.Errorf("lifecycle = %v, want ACTIVE", rec.GetLifecycle())
	}
	if rec.GetContractVersion() != int32(contractVersion) {
		t.Errorf("contract_version = %d, want %d", rec.GetContractVersion(), contractVersion)
	}
	if rec.GetId() != "node-a" {
		t.Errorf("id = %q, want node-a", rec.GetId())
	}
}

// TestRecordMapsPlatform verifies record() maps a manifest's platform into the proto:
// a manifest recording platform=linux yields PLATFORM_LINUX, while a manifest without a
// platform leaves the optional field unset (the additive default the seam reads as linux).
func TestRecordMapsPlatform(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()

	// A node whose manifest records platform=linux. record() verifies the manifest
	// digest only (not the binary), so no binary file is needed here.
	dir := filepath.Join(dataRoot, "plat-node")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dir, builder.ManifestFileName)
	body := fmt.Sprintf(
		`{"schema_version":%d,"id":"plat-node","timestamp":"2026-06-01T12:00:00Z","onion_url":"pppp.onion","binary_sha256":"x","platform":"linux"}`,
		builder.ManifestSchemaVersion)
	if err := os.WriteFile(manifestPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	manifestSum, err := builder.SHA256File(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(context.Background(), model.Node{ID: "plat-node", ManifestSHA256: manifestSum}); err != nil {
		t.Fatal(err)
	}

	// And a default node (seedRecordNode writes no platform field).
	seedRecordNode(t, store, dataRoot, "lin-node", "llll.onion")

	client := newConnectClient(t, store, nil, dataRoot)

	plat, err := client.GetNode(context.Background(), connect.NewRequest(&factoryv1.GetNodeRequest{Id: "plat-node"}))
	if err != nil {
		t.Fatalf("GetNode plat-node: %v", err)
	}
	if plat.Msg.GetNode().GetPlatform() != factoryv1.Platform_PLATFORM_LINUX {
		t.Errorf("platform = %v, want PLATFORM_LINUX", plat.Msg.GetNode().GetPlatform())
	}

	lin, err := client.GetNode(context.Background(), connect.NewRequest(&factoryv1.GetNodeRequest{Id: "lin-node"}))
	if err != nil {
		t.Fatalf("GetNode lin-node: %v", err)
	}
	if lin.Msg.GetNode().Platform != nil {
		t.Errorf("platform = %v, want unset for a pre-platform manifest", lin.Msg.GetNode().GetPlatform())
	}
}

// TestListServesProvisioningRecords verifies that ListNodes returns all seeded nodes.
func TestListServesProvisioningRecords(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")

	client := newConnectClient(t, store, nil, dataRoot)
	resp, err := client.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{}))
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	msg := resp.Msg
	if msg.GetContractVersion() != int32(contractVersion) {
		t.Errorf("contract_version = %d, want %d", msg.GetContractVersion(), contractVersion)
	}
	if len(msg.GetNodes()) != 1 {
		t.Fatalf("got %d records, want 1", len(msg.GetNodes()))
	}
	rec := msg.GetNodes()[0]
	if rec.GetOnionUrl() != "aaaa.onion" {
		t.Errorf("onion_url = %q, want aaaa.onion", rec.GetOnionUrl())
	}
	if rec.GetControlPath() != "/node-a" {
		t.Errorf("control_path = %q, want /node-a", rec.GetControlPath())
	}
	if rec.GetLifecycle() != factoryv1.Lifecycle_LIFECYCLE_ACTIVE {
		t.Errorf("lifecycle = %v, want ACTIVE", rec.GetLifecycle())
	}
	if msg.GetCursor() <= 0 {
		t.Errorf("cursor = %d, want > 0", msg.GetCursor())
	}
}

// TestListSinceFiltersByCursor verifies incremental sync: only nodes newer than
// the cursor are returned, and the cursor advances.
func TestListSinceFiltersByCursor(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")

	client := newConnectClient(t, store, nil, dataRoot)

	first, err := client.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{}))
	if err != nil {
		t.Fatalf("ListNodes first: %v", err)
	}
	cursor := first.Msg.GetCursor()

	seedRecordNode(t, store, dataRoot, "node-b", "bbbb.onion")

	delta, err := client.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{Since: cursor}))
	if err != nil {
		t.Fatalf("ListNodes delta: %v", err)
	}
	nodes := delta.Msg.GetNodes()
	if len(nodes) != 1 || nodes[0].GetId() != "node-b" {
		t.Fatalf("since=%d returned %v, want only node-b", cursor, nodes)
	}
	if delta.Msg.GetCursor() <= cursor {
		t.Errorf("cursor did not advance: %d <= %d", delta.Msg.GetCursor(), cursor)
	}

	// Caught up: nothing newer than the latest cursor.
	none, err := client.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{Since: delta.Msg.GetCursor()}))
	if err != nil {
		t.Fatalf("ListNodes caught-up: %v", err)
	}
	if len(none.Msg.GetNodes()) != 0 {
		t.Errorf("expected no new nodes, got %d", len(none.Msg.GetNodes()))
	}
	if none.Msg.GetCursor() != delta.Msg.GetCursor() {
		t.Errorf("cursor changed with no new nodes: %d != %d", none.Msg.GetCursor(), delta.Msg.GetCursor())
	}
}

// TestListSkipsTamperedNode verifies that a node with a tampered manifest is
// silently skipped rather than failing the whole list response.
func TestListSkipsTamperedNode(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")
	seedRecordNode(t, store, dataRoot, "node-b", "bbbb.onion")

	bad := filepath.Join(dataRoot, "node-a", builder.ManifestFileName)
	if err := os.WriteFile(bad, []byte(`{"schema_version":1,"id":"node-a"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	client := newConnectClient(t, store, nil, dataRoot)
	resp, err := client.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{}))
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	nodes := resp.Msg.GetNodes()
	if len(nodes) != 1 || nodes[0].GetId() != "node-b" {
		t.Fatalf("tampered node should be skipped, got %v", nodes)
	}
}

// TestListAdvancesCursorPastTamperedNode verifies the incremental cursor advances
// past a skipped (tampered) node even when that node holds the HIGHEST seq. Otherwise
// the monitor's sync would refetch that node from the DB on every round and never
// make progress. The tampered node is seeded LAST so it owns the max seq.
func TestListAdvancesCursorPastTamperedNode(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion") // healthy, lower seq
	seedRecordNode(t, store, dataRoot, "node-b", "bbbb.onion") // tampered below, highest seq

	bad := filepath.Join(dataRoot, "node-b", builder.ManifestFileName)
	if err := os.WriteFile(bad, []byte(`{"schema_version":1,"id":"node-b"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// The cursor the seam must report is the max seq across ALL rows examined,
	// including the skipped one.
	rows, err := store.ListSince(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var maxSeq int64
	for _, r := range rows {
		if r.Seq > maxSeq {
			maxSeq = r.Seq
		}
	}

	client := newConnectClient(t, store, nil, dataRoot)
	resp, err := client.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{}))
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	if got := resp.Msg.GetNodes(); len(got) != 1 || got[0].GetId() != "node-a" {
		t.Fatalf("got %v, want only node-a", got)
	}
	if resp.Msg.GetCursor() != maxSeq {
		t.Fatalf("cursor = %d, want %d (must advance past the tampered highest-seq node)", resp.Msg.GetCursor(), maxSeq)
	}
}

// TestDeleteSoftRevokesAndPropagatesOverSeam verifies that deleting a node flips
// it to revoked and the revoke surfaces in the next incremental sync.
func TestDeleteSoftRevokesAndPropagatesOverSeam(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")

	client := newConnectClient(t, store, nil, dataRoot)

	synced, err := client.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{}))
	if err != nil {
		t.Fatalf("ListNodes pre-revoke: %v", err)
	}
	if len(synced.Msg.GetNodes()) != 1 || synced.Msg.GetNodes()[0].GetLifecycle() != factoryv1.Lifecycle_LIFECYCLE_ACTIVE {
		t.Fatalf("pre-revoke list = %+v", synced.Msg.GetNodes())
	}
	cursor := synced.Msg.GetCursor()

	_, err = client.DeleteNode(context.Background(), connect.NewRequest(&factoryv1.DeleteNodeRequest{Id: "node-a"}))
	if err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	// The row is KEPT: GetNode still serves it, now revoked.
	n, err := store.Get(context.Background(), "node-a")
	if err != nil {
		t.Fatalf("revoked node should still exist: %v", err)
	}
	if n.Lifecycle != model.LifecycleRevoked {
		t.Errorf("lifecycle = %q, want revoked", n.Lifecycle)
	}

	// The revoke propagates over the seam: seq advanced so the node re-surfaces.
	delta, err := client.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{Since: cursor}))
	if err != nil {
		t.Fatalf("ListNodes delta: %v", err)
	}
	deltaNodes := delta.Msg.GetNodes()
	if len(deltaNodes) != 1 || deltaNodes[0].GetId() != "node-a" {
		t.Fatalf("revoke did not propagate, delta = %+v", deltaNodes)
	}
	if deltaNodes[0].GetLifecycle() != factoryv1.Lifecycle_LIFECYCLE_REVOKED {
		t.Errorf("propagated lifecycle = %v, want REVOKED", deltaNodes[0].GetLifecycle())
	}
	if deltaNodes[0].GetRevokedAt() == "" {
		t.Error("propagated record missing revoked_at")
	}
	if delta.Msg.GetCursor() <= cursor {
		t.Errorf("cursor did not advance on revoke: %d <= %d", delta.Msg.GetCursor(), cursor)
	}
}

// TestDeleteUnknownNodeReturnsNotFound verifies CodeNotFound for an unknown id.
func TestDeleteUnknownNodeReturnsNotFound(t *testing.T) {
	store := newMemStore(t)
	client := newConnectClient(t, store, nil, t.TempDir())
	_, err := client.DeleteNode(context.Background(), connect.NewRequest(&factoryv1.DeleteNodeRequest{Id: "ghost"}))
	if err == nil {
		t.Fatal("expected error for unknown node, got nil")
	}
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeNotFound {
		t.Fatalf("want CodeNotFound, got %v", err)
	}
}

// TestGetTamperedReturnsFailedPrecondition verifies CodeFailedPrecondition when
// a node's manifest has been tampered with.
func TestGetTamperedReturnsFailedPrecondition(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")

	bad := filepath.Join(dataRoot, "node-a", builder.ManifestFileName)
	if err := os.WriteFile(bad, []byte(`{"schema_version":1,"id":"node-a"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	client := newConnectClient(t, store, nil, dataRoot)
	_, err := client.GetNode(context.Background(), connect.NewRequest(&factoryv1.GetNodeRequest{Id: "node-a"}))
	if err == nil {
		t.Fatal("expected error for tampered node, got nil")
	}
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("want CodeFailedPrecondition, got %v", err)
	}
}
