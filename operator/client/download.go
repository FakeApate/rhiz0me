package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
)

var (
	ErrManifestMismatch = errors.New("manifest does not match the Trust DB record")
	ErrBinaryMismatch   = errors.New("binary does not match its manifest")
	ErrTargetExists     = errors.New("target file already exists")
)

// DownloadVerified writes the node binary and manifest into dir as "node" and
// "manifest.json". The manifest must hash to manifestSHA256 and the binary to
// the manifest's binary_sha256; nothing reaches its final name before both pass.
func (c *Client) DownloadVerified(ctx context.Context, id, manifestSHA256, dir string) (binPath, manifestPath string, err error) {
	binPath = filepath.Join(dir, "node")
	manifestPath = filepath.Join(dir, "manifest.json")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	for _, p := range []string{binPath, manifestPath} {
		if _, err := os.Lstat(p); err == nil {
			return "", "", fmt.Errorf("%w: %s", ErrTargetExists, p)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", "", err
		}
	}

	manifestTmp, manifestSum, err := c.fetchTemp(ctx, id, factoryv1.ArtifactKind_ARTIFACT_KIND_MANIFEST, dir)
	if err != nil {
		return "", "", err
	}
	defer os.Remove(manifestTmp) // no-op after a successful rename
	if manifestSum != manifestSHA256 {
		return "", "", ErrManifestMismatch
	}
	raw, err := os.ReadFile(manifestTmp)
	if err != nil {
		return "", "", err
	}
	var m struct {
		BinarySHA256 string `json:"binary_sha256"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", "", fmt.Errorf("parse manifest: %w", err)
	}

	binTmp, binSum, err := c.fetchTemp(ctx, id, factoryv1.ArtifactKind_ARTIFACT_KIND_BINARY, dir)
	if err != nil {
		return "", "", err
	}
	defer os.Remove(binTmp)
	if binSum != m.BinarySHA256 {
		return "", "", ErrBinaryMismatch
	}
	if err := os.Chmod(binTmp, 0o755); err != nil {
		return "", "", err
	}
	if err := os.Rename(binTmp, binPath); err != nil {
		return "", "", err
	}
	if err := os.Rename(manifestTmp, manifestPath); err != nil {
		os.Remove(binPath)
		return "", "", err
	}
	return binPath, manifestPath, nil
}

// fetchTemp streams one artifact into a temp file in dir and returns its path and hex SHA-256.
func (c *Client) fetchTemp(ctx context.Context, id string, kind factoryv1.ArtifactKind, dir string) (path, sum string, err error) {
	rc, err := c.DownloadArtifact(ctx, id, kind)
	if err != nil {
		return "", "", err
	}
	defer rc.Close()
	f, err := os.CreateTemp(dir, ".rhiz0me-*")
	if err != nil {
		return "", "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), rc)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", "", err
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), nil
}
