package store

// The estate mirror: a durable local copy of the estate the monitor learns about from
// the registry seam, plus the sync cursor/health, the prober-observed health/config/
// sysinfo, the audit log, and build history. It is the monitor's authoritative view
// while the Factory is offline (most of the time, by design), so it is persisted, not a
// volatile cache.
//
// Two backends implement Store, selected by DSN (mirroring the factory's trust store):
// SQLite (the default; local dev, the offline path, tests) and Postgres (the deployment
// backend, the shared `config` database). The per-table accessors are split by concern:
// store_roster.go (nodes), store_samples.go (prober-observed health/config/sysinfo),
// store_desired.go (operator intent), store_events.go (audit log), store_builds.go
// (build history); each has a SQLite method (store_*.go) and a Postgres method
// (store_pg.go).

import (
	"context"
	"strings"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/pg"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/sqlite"
)

// Kernel aliases: boundary types defined in model, re-exported here so callers
// that import only this package continue to compile without change.
type SyncState = model.SyncState
type DesiredConfig = model.DesiredConfig
type BuildSummary = model.BuildSummary

// ErrNotFound is returned when a node is not in the mirror.
var ErrNotFound = model.ErrNotFound

// Store is the monitor-db persistence. A SQLite store (the fallback: local dev, tests) and
// a Postgres store (deployment) implement it; OpenStore selects one by DSN.
type Store interface {
	Close() error

	// sync cursor / health (store.go accessors)
	Cursor(ctx context.Context) (int64, error)
	SyncStatus(ctx context.Context) (SyncState, error)
	SetSyncResult(ctx context.Context, cursor int64, syncErr error) error

	// roster (store_roster.go)
	UpsertNodes(ctx context.Context, recs []model.NodeRecord) error
	ListNodes(ctx context.Context) ([]model.NodeRecord, error)
	GetNode(ctx context.Context, id string) (model.NodeRecord, error)
	DeleteNode(ctx context.Context, id string) error
	Lifecycles(ctx context.Context) (map[string]string, error)

	// prober-observed health / config / sysinfo (store_samples.go)
	RecordSample(ctx context.Context, h model.HealthSample) error
	LatestSample(ctx context.Context, id string) (model.HealthSample, bool, error)
	LatestSamples(ctx context.Context) (map[string]model.HealthSample, error)
	RecordConfig(ctx context.Context, nodeID string, cfg model.NodeConfig) error
	ConfigFor(ctx context.Context, id string) (model.NodeConfig, bool, error)
	LatestConfigs(ctx context.Context) (map[string]model.NodeConfig, error)
	RecordSysInfo(ctx context.Context, nodeID string, si model.SysInfo) error
	LatestSysInfo(ctx context.Context) (map[string]model.SysInfo, error)
	SysInfoFor(ctx context.Context, id string) (model.SysInfo, bool, error)

	// operator intent (store_desired.go)
	SetDesired(ctx context.Context, nodeID string, cfg model.NodeConfig) error
	DesiredConfig(ctx context.Context, id string) (DesiredConfig, bool, error)
	AllDesired(ctx context.Context) (map[string]DesiredConfig, error)
	MarkDesiredApplied(ctx context.Context, id string) error
	MarkDesiredError(ctx context.Context, id, msg string) error

	// audit log (store_events.go)
	RecordEvent(ctx context.Context, ev model.Event) (model.Event, error)
	ListEvents(ctx context.Context, since int64, limit int) ([]model.Event, int64, error)

	// build history (store_builds.go)
	UpsertBuild(ctx context.Context, b BuildSummary) error
	ListBuilds(ctx context.Context) ([]BuildSummary, error)
}

// OpenStore opens the monitor store named by dsn. A postgres:// or postgresql:// URL opens
// the Postgres backend; any other value is a SQLite file path (or :memory:).
func OpenStore(dsn string) (Store, error) {
	if isPostgresDSN(dsn) {
		return pg.New(dsn)
	}
	return sqlite.New(dsn)
}

// isPostgresDSN reports whether dsn is a Postgres connection URL.
func isPostgresDSN(dsn string) bool {
	return strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://")
}
