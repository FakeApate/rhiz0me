package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/services/factory/builder"
)

// Revoke adds a marker and never touches the credential: the vault is write-only.
func TestDeleteNodeMarksRevokedInVault(t *testing.T) {
	store := newMemStore(t)
	dataRoot, vault := t.TempDir(), t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")
	cred := filepath.Join(vault, "node-a"+builder.CredSuffix)
	if err := os.WriteFile(cred, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	svc := NewFactoryServer(store, nil, vault, dataRoot)
	if _, err := svc.DeleteNode(context.Background(), connect.NewRequest(&factoryv1.DeleteNodeRequest{Id: "node-a"})); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "node-a"+builder.RevokedSuffix)); err != nil {
		t.Fatalf("revocation marker missing: %v", err)
	}
	if got, err := os.ReadFile(cred); err != nil || string(got) != "x" {
		t.Fatalf("credential changed by revoke: %q, %v", got, err)
	}
}

func TestDeleteNodeReportsFailedMarker(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")
	// A regular file where the vault directory should be makes the marker write fail.
	vault := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(vault, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	svc := NewFactoryServer(store, nil, vault, dataRoot)
	_, err := svc.DeleteNode(context.Background(), connect.NewRequest(&factoryv1.DeleteNodeRequest{Id: "node-a"}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("DeleteNode err = %v, want CodeInternal", err)
	}
}
