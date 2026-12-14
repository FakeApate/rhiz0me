// Package pgmigrate applies ordered SQL migrations to a Postgres database. It is the
// runtime applier for the centralized db/ schema: atlas authors the files, this reads them
// from a directory and applies the unapplied ones, recording each in schema_migrations.
package pgmigrate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Migration is one ordered migration: Version is the file's base name (the ledger key) and
// SQL is its contents.
type Migration struct {
	Version string
	SQL     string
}

// ReadMigrations returns the *.sql files in dir as Migrations sorted by filename, which is
// the apply order. A directory with no .sql files is not an error (nothing to apply).
func ReadMigrations(dir string) ([]Migration, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".sql" {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	out := make([]Migration, 0, len(names))
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		out = append(out, Migration{Version: n, SQL: string(b)})
	}
	return out, nil
}

// Apply opens dsn (simple query protocol, so a multi-statement migration runs in one Exec
// and it is pgbouncer-friendly), ensures the schema_migrations ledger exists, and applies
// every migration in dir not yet recorded, in filename order, each in its own transaction.
// It is idempotent: a database already at a version skips it, so the first run against an
// already-migrated database is a no-op.
func Apply(ctx context.Context, dsn, dir string) error {
	migs, err := ReadMigrations(dir)
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("parse dsn: %w", err)
	}
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()

	if _, err := pool.Exec(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY)`); err != nil {
		return err
	}
	for _, m := range migs {
		var seen int
		err := pool.QueryRow(ctx,
			`SELECT 1 FROM schema_migrations WHERE version = $1`, m.Version).Scan(&seen)
		if err == nil {
			continue // already applied
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := applyOne(ctx, pool, m); err != nil {
			return err
		}
	}
	return nil
}

func applyOne(ctx context.Context, pool *pgxpool.Pool, m Migration) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, m.SQL); err != nil {
		return fmt.Errorf("migration %s: %w", m.Version, err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO schema_migrations (version) VALUES ($1)`, m.Version); err != nil {
		return fmt.Errorf("migration %s: record ledger: %w", m.Version, err)
	}
	return tx.Commit(ctx)
}
