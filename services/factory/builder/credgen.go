package builder

// Running credgen (the Rust key minter) and reading back the `.onion` it writes.
// credgen drops the identity key, the client-auth files, and an `hs_onion`
// sidecar into the keys dir; runCredgen returns the address from that sidecar.

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// onionFileName is the plain-text sidecar credgen writes next to the keys.
const onionFileName = "hs_onion"

// runCredgen mints the key material into keysDir by exec'ing credgenExe with
// idKey, then returns the minted .onion address read from the hs_onion sidecar.
func runCredgen(ctx context.Context, out io.Writer, credgenExe, idKey, keysDir string) (string, error) {
	cmd := exec.CommandContext(ctx, credgenExe, idKey)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("running credgen: %w", err)
	}
	onionPath := filepath.Join(keysDir, onionFileName)
	data, err := os.ReadFile(onionPath)
	if err != nil {
		return "", fmt.Errorf("reading minted onion %s: %w", onionPath, err)
	}
	return strings.TrimSpace(string(data)), nil
}
