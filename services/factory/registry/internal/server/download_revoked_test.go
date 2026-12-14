package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/services/factory/builder"
	istore "github.com/fakeapate/rhiz0me/services/factory/registry/internal/store"
)

func TestDownloadArtifactRefusesRevokedNode(t *testing.T) {
	store := newMemStore(t)
	dataRoot, vault := t.TempDir(), t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")
	svc := NewFactoryServer(store, nil, vault, dataRoot)
	if _, err := svc.DeleteNode(context.Background(), connect.NewRequest(&factoryv1.DeleteNodeRequest{Id: "node-a"})); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}

	client := newConnectClient(t, store, nil, dataRoot)
	for _, kind := range []factoryv1.ArtifactKind{factoryv1.ArtifactKind_ARTIFACT_KIND_BINARY, factoryv1.ArtifactKind_ARTIFACT_KIND_MANIFEST} {
		stream, err := client.DownloadArtifact(context.Background(), connect.NewRequest(&factoryv1.DownloadArtifactRequest{Id: "node-a", Kind: kind}))
		if err == nil {
			for stream.Receive() {
				t.Fatalf("%v: received a chunk for a revoked node", kind)
			}
			err = stream.Err()
		}
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || err == nil || !strings.Contains(err.Error(), "node revoked") {
			t.Fatalf("%v: err = %v, want FailedPrecondition node revoked", kind, err)
		}
	}
}

// downloadChunks runs DownloadArtifact and returns the chunk count and the stream error.
func downloadChunks(t *testing.T, dataRoot string, store istore.Store, kind factoryv1.ArtifactKind) (int, error) {
	t.Helper()
	client := newConnectClient(t, store, nil, dataRoot)
	stream, err := client.DownloadArtifact(context.Background(), connect.NewRequest(&factoryv1.DownloadArtifactRequest{Id: "node-a", Kind: kind}))
	if err != nil {
		return 0, err
	}
	n := 0
	for stream.Receive() {
		n++
	}
	return n, stream.Err()
}

func TestDownloadArtifactRefusesTamperedBinary(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")
	if err := os.WriteFile(filepath.Join(dataRoot, "node-a", builder.NodeFileName), []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	n, err := downloadChunks(t, dataRoot, store, factoryv1.ArtifactKind_ARTIFACT_KIND_BINARY)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || n != 0 {
		t.Fatalf("chunks = %d, err = %v, want FailedPrecondition and no chunks", n, err)
	}
}

func TestDownloadArtifactRefusesTamperedManifest(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")
	if err := os.WriteFile(filepath.Join(dataRoot, "node-a", builder.ManifestFileName), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := downloadChunks(t, dataRoot, store, factoryv1.ArtifactKind_ARTIFACT_KIND_MANIFEST)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || n != 0 {
		t.Fatalf("chunks = %d, err = %v, want FailedPrecondition and no chunks", n, err)
	}
}
