package builder

// The Factory's side of the vault (ADR 0006). The Factory only ever creates files there:
// it never reads, overwrites, or deletes one. A credential is deposited as
// <id>.auth_private once the node is recorded; a revoke adds <id>.revoked beside it, and
// the Tor client's watcher drops every credential that has a marker.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Vault file suffixes: a node's credential and its revocation marker.
const (
	CredSuffix    = ".auth_private"
	RevokedSuffix = ".revoked"
)

// authPrivName is the access credential credgen mints into a node's keys/ folder.
const authPrivName = "hs_client_auth.auth_private"

// AuthPrivPath is where a built node's access credential waits for Deposit.
func AuthPrivPath(nodeDir string) string {
	return filepath.Join(nodeDir, "keys", authPrivName)
}

// InstallAuthCred copies the client-auth private line at authPriv into the vault as
// <id>.auth_private and returns the path written. credgen already emits tor's format, so
// it drops straight in. The file must not exist yet: the vault is write-only, so an
// existing credential is never replaced. No-op (returns "") when authDir is empty.
func InstallAuthCred(authDir, id, authPriv string) (string, error) {
	if authDir == "" {
		return "", nil
	}
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		return "", fmt.Errorf("creating auth dir: %w", err)
	}
	in, err := os.Open(authPriv)
	if err != nil {
		return "", err
	}
	defer in.Close()
	dest := filepath.Join(authDir, id+CredSuffix)
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return dest, err
}

// Deposit moves a recorded node's access credential from its keys/ folder into the
// vault, then deletes the folder, so the vault holds the only copy. Call it only after
// the node is recorded in the Trust DB, so a failed build or a failed write never leaves
// anything in the vault. With no vault (authDir empty) the credential stays in place, as
// the only copy, and its path is returned instead.
func Deposit(authDir, nodeDir, id string) (path string, err error) {
	src := AuthPrivPath(nodeDir)
	if authDir == "" {
		return src, nil
	}
	dest, err := InstallAuthCred(authDir, id, src)
	if err != nil {
		return "", err
	}
	return dest, os.RemoveAll(filepath.Dir(src))
}

// MarkRevoked adds the <id>.revoked marker to the vault; the Tor client's watcher then
// drops the node's credential. An existing marker counts as success, so revoking twice is
// harmless. No-op when authDir is empty (no vault).
func MarkRevoked(authDir, id string) error {
	if authDir == "" {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(authDir, id+RevokedSuffix), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}
