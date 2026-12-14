package builder

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// A build that fails after credgen minted keys must not leave them on disk.
func TestBuildFailureRemovesNodeFolder(t *testing.T) {
	dir := t.TempDir()
	credgen := filepath.Join(dir, "credgen")
	// Stand-in credgen: writes the key files and the hs_onion sidecar next to $1.
	script := "#!/bin/sh\nd=$(dirname \"$1\")\n: >\"$1\"; : >\"$d/hs_client_auth.pub\"; : >\"$d/hs_client_auth.auth_private\"\necho x.onion >\"$d/hs_onion\"\n"
	if err := os.WriteFile(credgen, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "nodes")
	_, err := Build(context.Background(), io.Discard, Options{
		CredgenExe:    credgen,
		CargoManifest: filepath.Join(dir, "missing", "Cargo.toml"), // cargo fails (or is absent)
		OutputDir:     out,
		ID:            "n1",
	})
	if err == nil {
		t.Fatal("Build succeeded with a missing Cargo.toml")
	}
	if _, serr := os.Stat(filepath.Join(out, "n1")); !os.IsNotExist(serr) {
		t.Fatalf("node folder still exists after failed build (stat err %v)", serr)
	}
}

func mintKeys(t *testing.T) (keysDir, authPriv string) {
	t.Helper()
	keysDir = filepath.Join(t.TempDir(), "keys")
	if err := os.MkdirAll(keysDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"hs_identity.key", "hs_client_auth.pub", "hs_client_auth.auth_private", "hs_onion"} {
		if err := os.WriteFile(filepath.Join(keysDir, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return keysDir, filepath.Join(keysDir, "hs_client_auth.auth_private")
}

func TestScrubKeysKeepsOnlyCredential(t *testing.T) {
	keysDir, authPriv := mintKeys(t)
	if err := scrubKeys(keysDir, authPriv); err != nil {
		t.Fatalf("scrubKeys: %v", err)
	}
	entries, _ := os.ReadDir(keysDir)
	if len(entries) != 1 || entries[0].Name() != authPrivName {
		t.Fatalf("left %v, want only the credential", entries)
	}
}
