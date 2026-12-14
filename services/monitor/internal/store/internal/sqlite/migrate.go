package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// applyMigrations runs every embedded migration not yet recorded in
// schema_migrations, in filename order, each in its own transaction. atlas
// authors the files at dev time; this is the runtime executor, so no atlas
// binary is needed and an in-memory DB migrates in-process.
func applyMigrations(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY)`); err != nil {
		return err
	}
	files, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)

	for _, f := range files {
		version := path.Base(f)
		var seen int
		err := db.QueryRowContext(ctx,
			`SELECT 1 FROM schema_migrations WHERE version = ?`, version).Scan(&seen)
		if err == nil {
			continue // already applied
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		stmt, err := migrationsFS.ReadFile(f)
		if err != nil {
			return err
		}
		if err := applyOne(ctx, db, version, string(stmt)); err != nil {
			return err
		}
	}
	return nil
}

// applyOne runs one migration and records it in the ledger within a single
// transaction scoped to this call, so the rollback fires per migration rather
// than accumulating across the loop.
func applyOne(ctx context.Context, db *sql.DB, version, stmt string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // no-op once committed

	// modernc.org/sqlite execs every statement in a multi-statement string,
	// so a migration file with several DDL statements applies in one call.
	if _, err := tx.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("migration %s: %w", version, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version) VALUES (?)`, version); err != nil {
		return fmt.Errorf("migration %s: record ledger: %w", version, err)
	}
	return tx.Commit()
}
