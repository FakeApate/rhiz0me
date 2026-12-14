package builder

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallAuthCredPublishesToVault(t *testing.T) {
	src := filepath.Join(t.TempDir(), "hs_client_auth.auth_private")
	const body = "onion:descriptor:x25519:KEYDATA"
	if err := os.WriteFile(src, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	vault := filepath.Join(t.TempDir(), "vault")

	dest, err := InstallAuthCred(vault, "node-1", src)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(vault, "node-1.auth_private")
	if dest != want {
		t.Fatalf("dest = %q, want %q", dest, want)
	}

	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != body {
		t.Fatalf("credential body = %q, want %q", got, body)
	}

	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("credential perms = %o, want 600", perm)
	}
}

func TestInstallAuthCredNoopWhenUnset(t *testing.T) {
	dest, err := InstallAuthCred("", "node-1", "/does/not/matter")
	if err != nil {
		t.Fatalf("expected no-op, got %v", err)
	}
	if dest != "" {
		t.Fatalf("dest = %q, want empty", dest)
	}
}

func TestInstallAuthCredNeverReplaces(t *testing.T) {
	src := filepath.Join(t.TempDir(), "cred")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	vault := t.TempDir()
	existing := filepath.Join(vault, "node-1"+CredSuffix)
	if err := os.WriteFile(existing, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallAuthCred(vault, "node-1", src); err == nil {
		t.Fatal("want error: the vault is write-only and must not replace a credential")
	}
	if got, _ := os.ReadFile(existing); string(got) != "old" {
		t.Fatalf("existing credential changed to %q", got)
	}
}

func TestDepositMovesCredentialIntoVault(t *testing.T) {
	nodeDir := t.TempDir()
	src := AuthPrivPath(nodeDir)
	if err := os.MkdirAll(filepath.Dir(src), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("cred"), 0o600); err != nil {
		t.Fatal(err)
	}
	vault := t.TempDir()

	dest, err := Deposit(vault, nodeDir, "node-1")
	if err != nil {
		t.Fatalf("Deposit: %v", err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "cred" {
		t.Fatalf("vault credential = %q, want %q", got, "cred")
	}
	if _, err := os.Stat(filepath.Dir(src)); !os.IsNotExist(err) {
		t.Fatalf("keys folder still exists after deposit (stat err %v)", err)
	}
}

func TestDepositWithoutVaultKeepsCredential(t *testing.T) {
	nodeDir := t.TempDir()
	path, err := Deposit("", nodeDir, "node-1")
	if err != nil || path != AuthPrivPath(nodeDir) {
		t.Fatalf("Deposit = %q, %v; want %q, nil", path, err, AuthPrivPath(nodeDir))
	}
}

func TestMarkRevokedCreatesMarkerOnce(t *testing.T) {
	vault := t.TempDir()
	for range 2 { // a second revoke is harmless
		if err := MarkRevoked(vault, "node-1"); err != nil {
			t.Fatalf("MarkRevoked: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(vault, "node-1"+RevokedSuffix)); err != nil {
		t.Fatalf("marker missing: %v", err)
	}
}
