package model

// RosterPage mirrors the registry's list envelope: the contract version, the next
// cursor, and the batch of node records returned by a ListNodes call. The RegistryClient
// maps the wire response into this type; the Syncer consumes it.
type RosterPage struct {
	ContractVersion int
	Cursor          int64
	Nodes           []NodeRecord
}

// NodeEvent is one roster change the registry pushed over WatchNodes: the change kind
// plus the affected node's record. For a RosterRemoved kind only Record.ID is meaningful.
type NodeEvent struct {
	Kind   RosterChangeKind
	Record NodeRecord
}

// JobEvent mirrors one frame of the registry's build event stream: a "state"
// transition or a "log" line of build output.
type JobEvent struct {
	Type  string
	State string
	Error string
	Line  string
}
