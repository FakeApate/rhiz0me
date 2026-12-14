package model

import "errors"

// ErrNotFound is returned when a node is not in the mirror.
var ErrNotFound = errors.New("node not found")

// SyncState is the mirror's sync health, surfaced to the gateway so it can render
// "factory offline" honestly rather than guessing.
type SyncState struct {
	Cursor     int64  `json:"cursor"`
	LastSyncAt string `json:"lastSyncAt"`
	LastError  string `json:"lastError"`
}

// DesiredConfig is a node's intended runtime config (ports + inventory source list)
// plus reconcile bookkeeping. UpdatedAt moves on every operator edit;
// AppliedAt/AttemptedAt/LastError record the last reconcile attempt so a rejected
// desired backs off until edited again.
type DesiredConfig struct {
	Ports       map[string]string
	Inventory   []string
	UpdatedAt   string
	AppliedAt   string
	AttemptedAt string
	LastError   string
}

// BuildSummary is one row of build history: the lifecycle of a single mint job the
// build bridge observed. FinishedAt/Error are empty until the job terminates.
type BuildSummary struct {
	JobID      string `json:"job_id"`
	NodeID     string `json:"node_id"`
	State      string `json:"state"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at,omitempty"`
	Error      string `json:"error,omitempty"`
}
