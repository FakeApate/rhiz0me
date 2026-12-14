package model

import (
	"errors"
	"path/filepath"
	"time"
)

// ErrNotFound is returned when a node does not exist in the trust store.
var ErrNotFound = errors.New("node not found")

// NodeDir returns the on-disk folder for a node: <dataRoot>/<id>. The location is
// derived from the configured data root + the node id, so the database stores no host
// path and a deployment can be moved by repointing RHIZ0ME_DATA.
func NodeDir(dataRoot, id string) string {
	return filepath.Join(dataRoot, id)
}

// LifecycleActive is the default lifecycle value for a node that has not been revoked.
const LifecycleActive = "active"

// LifecycleRevoked is the lifecycle value for a soft-revoked node.
const LifecycleRevoked = "revoked"

// Node records one generated node: its UUID and the SHA-256 of its manifest.json
// (a fingerprint of the build's provenance), plus its lifecycle. The artifacts live
// on disk at <data_root>/<id>/; the location is derived from the configured data root
// and the id, so no host path is stored.
type Node struct {
	ID             string `json:"id"`
	ManifestSHA256 string `json:"manifestSha256"`
	// Lifecycle is the node's provisioning state ("active" or "revoked"). A revoked
	// node keeps its row (soft-revoke) so the seam can propagate the revocation.
	Lifecycle string `json:"lifecycle"`
	// RevokedAt is the RFC3339 time the node was revoked, empty while active.
	RevokedAt string `json:"revokedAt,omitempty"`
}

// NodeSeq pairs a node with its seq: the monotonic cursor the seam uses for
// incremental sync. seq advances on insert and on revoke.
type NodeSeq struct {
	Node
	Seq int64
}

// AuditEntry is one row of the append-only audit log.
type AuditEntry struct {
	TS     string
	NodeID string
	Action string
	Detail string
}

// NodeChangeKind classifies a live roster delta the factory pushes over WatchNodes:
// ADDED on mint, UPDATED on revoke. REMOVED is reserved (rhiz0me soft-revokes, keeping the
// record) for a future hard delete and is not emitted yet.
type NodeChangeKind int

const (
	NodeAdded NodeChangeKind = iota + 1
	NodeUpdated
	NodeRemoved
)

// NodeDelta is one roster change carried over the hub: the kind plus the node id. The
// WatchNodes handler re-reads the node by id and composes the full provisioning record
// at send time, so the delta itself stays small and a delta dropped under load is healed
// by the monitor's periodic ListNodes reconcile.
type NodeDelta struct {
	Kind NodeChangeKind
	ID   string
}

// JobState is the lifecycle of one mint.
type JobState string

const (
	JobQueued    JobState = "queued"
	JobRunning   JobState = "running"
	JobSucceeded JobState = "succeeded"
	JobFailed    JobState = "failed"
)

// JobEvent is one item in a job's event stream, surfaced over the factory.v1 WatchJob seam.
// Type is "state" (a lifecycle transition) or "log" (one line of build output).
type JobEvent struct {
	Type  string   `json:"type"`
	State JobState `json:"state,omitempty"`
	Error string   `json:"error,omitempty"`
	Line  string   `json:"line,omitempty"`
}

// JobSnapshot is the GET /jobs/:id view (a poll fallback for the event stream).
type JobSnapshot struct {
	JobID  string   `json:"job_id"`
	NodeID string   `json:"node_id"`
	State  JobState `json:"state"`
	Error  string   `json:"error,omitempty"`
}

// JobView is a read-only snapshot of one job for listing. Get/WatchJob cover a single
// job's live detail; List covers the set (newest first).
type JobView struct {
	JobID, NodeID string
	State         JobState
	Error         string
	CreatedAt     time.Time
	StartedAt     time.Time
	FinishedAt    time.Time
}
