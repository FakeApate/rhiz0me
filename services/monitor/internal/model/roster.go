package model

// RosterChangeKind classifies a roster delta the RosterHub fans out.
type RosterChangeKind int

const (
	// RosterAdded is a node newly mirrored from the registry.
	RosterAdded RosterChangeKind = iota + 1
	// RosterUpdated is a tracked node whose lifecycle changed (e.g. active->revoked).
	RosterUpdated
	// RosterRemoved is a node dropped from the mirror (a hard purge; soft-revoke keeps
	// revoked records, so this does not arise from the incremental cursor sync today).
	RosterRemoved
)

// RosterDelta is one membership/lifecycle change to the node roster. It carries only
// the kind and id; the gateway re-reads the full Node from the store at send time, so
// a delta is never stale.
type RosterDelta struct {
	Kind RosterChangeKind
	ID   string
}
