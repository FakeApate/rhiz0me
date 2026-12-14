package store

import (
	"context"
	"strings"

	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/store/internal/pg"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/store/internal/sqlite"
)

// ErrNotFound is returned when a node does not exist. Re-exported from model so
// callers that import only this package can use errors.Is without importing model.
var ErrNotFound = model.ErrNotFound

// Store is the factory's trust-DB persistence. Two implementations back it: a SQLite
// store (the fallback: local dev, the offline CLI, tests) and a Postgres store
// (deployment). OpenStore selects one by DSN.
type Store interface {
	Create(ctx context.Context, n model.Node) error
	Get(ctx context.Context, id string) (model.Node, error)
	ListSince(ctx context.Context, since int64) ([]model.NodeSeq, error)
	Revoke(ctx context.Context, id string) error
	Audit(ctx context.Context, nodeID string) ([]model.AuditEntry, error)
	// AuditOperator records an operator lifecycle event (operator_minted, operator_revoked).
	AuditOperator(ctx context.Context, name, action, detail string) error
	Close() error
}

// OpenStore opens the trust store named by dsn. A postgres:// or postgresql:// URL
// opens the Postgres backend; any other value is a SQLite file path (or :memory:).
func OpenStore(dsn string) (Store, error) {
	if isPostgresDSN(dsn) {
		s, err := pg.New(dsn)
		if err != nil {
			return nil, err
		}
		return s, nil
	}
	s, err := sqlite.New(dsn)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// isPostgresDSN reports whether dsn is a Postgres connection URL.
func isPostgresDSN(dsn string) bool {
	return strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://")
}
