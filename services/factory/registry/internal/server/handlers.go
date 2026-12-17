package server

import (
	"cmp"
	"fmt"
	"path/filepath"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/services/factory/builder"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/build"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	istore "github.com/fakeapate/rhiz0me/services/factory/registry/internal/store"
	"github.com/fakeapate/rhiz0me/services/internal/enumtok"
)

// nodeHandler serves the node registry API. Minting is asynchronous: it delegates
// builds to the Jobs manager and records the resulting node when the build commits.
type nodeHandler struct {
	store    istore.Store
	jobs     build.Jobs
	authDir  string // shared vault revocation markers go to; empty: no vault (local dev)
	dataRoot string // root under which each node's <id>/ folder lives
}

// newNodeHandler wires a handler to its store, the job manager that runs builds, the
// vault dir a revocation marker is added to on delete, and the data root the
// node folders are resolved against.
func newNodeHandler(store istore.Store, jobs build.Jobs, authDir, dataRoot string) *nodeHandler {
	return &nodeHandler{store: store, jobs: jobs, authDir: authDir, dataRoot: dataRoot}
}

// record composes a node's provisioning record, verifying its manifest against
// the stored trust anchor first so the seam never hands out a record for a build
// altered on disk. The onion address and digests come from that verified
// manifest; control_path and the literals come from the contract. The lifecycle
// is whatever the store row carries: a soft-revoked node keeps its row and its
// on-disk artifacts, so its record still verifies and propagates over the seam
// with lifecycle="revoked".
func (h *nodeHandler) record(node model.Node) (*factoryv1.ProvisioningRecord, error) {
	m, err := h.verifyManifest(node)
	if err != nil {
		return nil, err
	}
	lifecycle, _ := enumtok.Parse[factoryv1.Lifecycle](cmp.Or(node.Lifecycle, model.LifecycleActive))
	rec := &factoryv1.ProvisioningRecord{
		Id:              node.ID,
		ContractVersion: contractVersion,
		Lifecycle:       lifecycle,
		OnionUrl:        m.OnionURL,
		MgmtPort:        mgmtPort,
		ControlPath:     "/" + node.ID,
		ManifestSha256:  node.ManifestSHA256,
		BinarySha256:    m.BinarySHA256,
		MintedAt:        m.Timestamp,
	}
	if node.RevokedAt != "" {
		rec.RevokedAt = &node.RevokedAt
	}
	// A manifest minted before a field existed omits it, and the record leaves it unset.
	if p, ok := enumtok.Parse[factoryv1.Profile](m.Profile); ok {
		rec.Profile = &p
	}
	if a, ok := enumtok.Parse[factoryv1.Arch](m.Arch); ok {
		rec.Arch = &a
	}
	if p, ok := enumtok.Parse[factoryv1.Platform](m.Platform); ok {
		rec.Platform = &p
	}
	return rec, nil
}

// verifyManifest re-hashes the on-disk manifest and checks it against the digest
// the store recorded at creation time (the trust anchor), then returns the
// parsed manifest. A mismatch means manifest.json was altered after the build.
func (h *nodeHandler) verifyManifest(node model.Node) (builder.Manifest, error) {
	manifestPath := filepath.Join(model.NodeDir(h.dataRoot, node.ID), builder.ManifestFileName)
	sum, err := builder.SHA256File(manifestPath)
	if err != nil {
		return builder.Manifest{}, err
	}
	if sum != node.ManifestSHA256 {
		return builder.Manifest{}, fmt.Errorf("manifest digest mismatch: recorded %s, on disk %s", node.ManifestSHA256, sum)
	}
	return builder.ReadManifest(manifestPath)
}

// verifyBinary completes the chain of trust: it establishes that the manifest is
// intact (against the store), then checks the node binary against the digest the
// now-trusted manifest records for it. It returns the verified binary's path so the
// caller serves exactly the artifact that was hashed (the `node` binary).
func (h *nodeHandler) verifyBinary(node model.Node) (string, error) {
	m, err := h.verifyManifest(node)
	if err != nil {
		return "", err
	}
	path := filepath.Join(model.NodeDir(h.dataRoot, node.ID), builder.BinaryName(m.Platform, m.Arch))
	sum, err := builder.SHA256File(path)
	if err != nil {
		return "", err
	}
	if sum != m.BinarySHA256 {
		return "", fmt.Errorf("binary digest mismatch: manifest %s, on disk %s", m.BinarySHA256, sum)
	}
	return path, nil
}

// VerifyManifest and VerifyBinary expose the RPC download checks to the offline
// `nodes download` command, so both paths enforce one trust chain.
func VerifyManifest(dataRoot string, node model.Node) (builder.Manifest, error) {
	return (&nodeHandler{dataRoot: dataRoot}).verifyManifest(node)
}

func VerifyBinary(dataRoot string, node model.Node) (string, error) {
	return (&nodeHandler{dataRoot: dataRoot}).verifyBinary(node)
}
