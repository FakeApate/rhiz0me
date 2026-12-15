package model

import "github.com/fakeapate/rhiz0me/services/monitor/internal/gen"

// NodeRecord is the monitor's local copy of a Node Provisioning Record synced
// from the registry seam. The provisioning record itself is gen.ProvisioningRecord,
// whose typed seam contract is factory.v1.ProvisioningRecord (contracts/proto);
// SyncedAt is the one local-only addition, stamped by the store when the record is
// written and never carried over the wire (json:"-").
type NodeRecord struct {
	gen.ProvisioningRecord
	SyncedAt string `json:"-"`
}

// LifecycleRevoked is the registry's soft-revoke lifecycle state: the node is kept in the
// mirror (greyed in the SPA, not deleted) but is no longer operated. Untyped so it compares
// to both the gen.ProvisioningRecordLifecycle field and a plain string. The syncer debounces
// the node_revoked event on it; the prober skips probing a node in this state.
const LifecycleRevoked = "revoked"

// Revoked reports whether the node has been soft-revoked in the registry.
func (n NodeRecord) Revoked() bool { return string(n.Lifecycle) == LifecycleRevoked }

// NodeConfig is a node's mutable runtime config (held in memory), pushed via the
// node's control endpoint: a map of onion virtual port -> "host:port" raw-TCP proxy
// target, plus the inventory source list the node reads for GET /<id>/sysinfo. The
// monitor passes both through without interpreting them (the node is the authority on
// what they mean). It is an alias to the gen type so the wire shape is defined
// once, matching contracts/node-protocol/messages.schema.json.
type NodeConfig = gen.NodeConfig

// HostStats are the host values that change, as the node reports them. A nil field is a
// value the host cannot supply.
type HostStats struct {
	UptimeS        *int64        `json:"uptime_s,omitempty"`
	CPUUsedPct     *float64      `json:"cpu_used_pct,omitempty"`
	Load1          *float64      `json:"load1,omitempty"`
	Load5          *float64      `json:"load5,omitempty"`
	Load15         *float64      `json:"load15,omitempty"`
	MemTotalBytes  *uint64       `json:"mem_total_bytes,omitempty"`
	MemUsedBytes   *uint64       `json:"mem_used_bytes,omitempty"`
	SwapTotalBytes *uint64       `json:"swap_total_bytes,omitempty"`
	SwapUsedBytes  *uint64       `json:"swap_used_bytes,omitempty"`
	Temperatures   []Temperature `json:"temperatures,omitempty"`
}

// Temperature is one sensor reading.
type Temperature struct {
	Label   string  `json:"label"`
	Celsius float64 `json:"celsius"`
}

// SysInfo is the host telemetry the estate view shows.
type SysInfo struct {
	HostStats
	// User is the OS account the node process runs as.
	User string `json:"user,omitempty"`
}

// HealthPayload is the node's GET /<id> response: its config, the account it runs as and
// its host stats.
type HealthPayload struct {
	// The ports + inventory the node currently has, reusing the generated NodeConfig
	// so the shared fields never drift from the config push DTO.
	gen.NodeConfig
	// User is the OS account the node process runs as (geteuid -> name).
	User string `json:"user"`
	// Stats is nil when the node does not report typed stats.
	Stats *HostStats `json:"stats,omitempty"`
}

// HealthSample is one reachability probe of a node, produced by the prober. It is
// monitor-side state: the Factory knows nothing of it.
type HealthSample struct {
	NodeID    string
	CheckedAt string // RFC 3339
	Reachable bool
	RTTMs     int64
	Detail    string // HTTP status line, or a truncated error
}
