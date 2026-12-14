package sqlite

// The SQLite backend (the default: local dev, the offline path, tests). Pure-Go
// (modernc.org/sqlite), in-process, no extra service. This file holds the handle, the
// opener, and the sync-state accessors; the per-table methods live in store_roster.go,
// store_samples.go, store_desired.go, store_events.go, store_builds.go.

import (
	"context"
	"database/sql"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/sqlite/dbgen"
	_ "modernc.org/sqlite"
)

// sqliteStore is the SQLite-backed monitor-db handle.
type sqliteStore struct {
	db *sql.DB
	q  *dbgen.Queries
}

// New opens (or creates) the monitor-db at path and applies the schema.
func New(path string) (*sqliteStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One connection serializes all access: it avoids "database is locked" under
	// concurrent prober writes, and makes an in-memory test DB behave as a single
	// database rather than one-per-pooled-connection.
	db.SetMaxOpenConns(1)
	if err := applyMigrations(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.ExecContext(context.Background(),
		`INSERT OR IGNORE INTO sync_state (id, cursor) VALUES (1, 0)`); err != nil {
		db.Close()
		return nil, err
	}
	return &sqliteStore{db: db, q: dbgen.New(db)}, nil
}

// Close releases the database handle.
func (s *sqliteStore) Close() error { return s.db.Close() }

// Cursor returns the highest registry cursor the mirror has synced past.
func (s *sqliteStore) Cursor(ctx context.Context) (int64, error) {
	return s.q.GetCursor(ctx)
}

// SyncStatus returns the current sync health.
func (s *sqliteStore) SyncStatus(ctx context.Context) (model.SyncState, error) {
	row, err := s.q.GetSyncState(ctx)
	if err != nil {
		return model.SyncState{}, err
	}
	return model.SyncState{Cursor: row.Cursor, LastSyncAt: row.LastSyncAt, LastError: row.LastError}, nil
}

// SetSyncResult records the outcome of a sync round. On success it advances the cursor
// and clears the error; on failure it records the error and leaves the cursor where it
// was, so the mirror keeps serving the last good roster.
func (s *sqliteStore) SetSyncResult(ctx context.Context, cursor int64, syncErr error) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if syncErr != nil {
		return s.q.SetSyncError(ctx, dbgen.SetSyncErrorParams{LastSyncAt: now, LastError: syncErr.Error()})
	}
	return s.q.SetSyncOK(ctx, dbgen.SetSyncOKParams{Cursor: cursor, LastSyncAt: now})
}
