package builder

// The build manifest: the single definition shared by the builder (which writes
// it) and the registry (which reads and verifies it when serving artifacts). This
// struct defines the manifest layout; bump ManifestSchemaVersion when the layout
// changes.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// Artifact filenames laid out inside each node's <id>/ folder.
const (
	// NodeFileName is the built node binary.
	NodeFileName = "node"
	// ManifestFileName is the build-provenance manifest.
	ManifestFileName = "manifest.json"
)

// NodeBinary is the deposited node-binary filename, always NodeFileName ("node")
// since the node is Linux-only.
func NodeBinary() string {
	return NodeFileName
}

// ManifestSchemaVersion is the manifest.json layout version; consumers reject a
// manifest whose version they don't recognise.
const ManifestSchemaVersion = 1

// Manifest records the provenance of one generated node, written as
// manifest.json alongside the binary. BinarySHA256 is the tamper-detection
// digest of the node binary; the manifest file's own digest (recorded by the
// registry) anchors the chain of trust.
type Manifest struct {
	SchemaVersion int    `json:"schema_version"`
	ID            string `json:"id"`
	Timestamp     string `json:"timestamp"`
	OnionURL      string `json:"onion_url"`
	BinarySHA256  string `json:"binary_sha256"`
	// Profile is the build profile that produced this node: ProfileProd (hardened,
	// silent, stripped) or ProfileDebug (observable: logging, unstripped). Recorded
	// here so it rides the integrity chain and surfaces through the seam, marking a
	// debug node wherever it appears. Additive to schema v1: manifests minted before
	// profiles existed omit it, and an empty value is treated as prod.
	Profile string `json:"profile,omitempty"`
	// Arch is the target architecture this node was compiled for: ArchAMD64 (the
	// default) or ArchARMv6. Recorded here so it rides the integrity chain and
	// surfaces through the seam. Additive to schema v1: manifests minted before arch
	// existed omit it, and an empty value is treated as ArchAMD64.
	Arch string `json:"arch,omitempty"`
	// Platform is the target OS this node was compiled for: PlatformLinux (the only
	// supported platform). Recorded here so it rides the integrity chain and surfaces
	// through the seam. Additive to schema v1: manifests minted before platform existed
	// omit it, and an empty value is treated as PlatformLinux.
	Platform string `json:"platform,omitempty"`
}

// ReadManifest decodes and validates the manifest.json at path: it must carry the
// expected schema version and a non-empty id.
func ReadManifest(path string) (Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}
	if m.SchemaVersion != ManifestSchemaVersion {
		return Manifest{}, fmt.Errorf("manifest %s has schema version %d, want %d", path, m.SchemaVersion, ManifestSchemaVersion)
	}
	if m.ID == "" {
		return Manifest{}, fmt.Errorf("manifest %s has no id", path)
	}
	return m, nil
}

// writeManifest serializes m to path as indented JSON, writing to a temp file and
// renaming it into place so the manifest appears atomically: a reader sees either
// no manifest or a complete one. The manifest is the build's commit marker, so
// its appearance must be all-or-nothing.
func writeManifest(path string, m Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path) // atomic on the same filesystem
}

// SHA256File returns the hex-encoded SHA-256 digest of the file at path.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
