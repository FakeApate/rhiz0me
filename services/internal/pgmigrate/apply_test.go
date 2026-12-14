package pgmigrate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestApplyIsIdempotent applies a tiny migration twice and asserts the ledger holds exactly
// one row for it. Skips without RHIZ0ME_TEST_DB (a throwaway database, never a real one).
func TestApplyIsIdempotent(t *testing.T) {
	dsn := os.Getenv("RHIZ0ME_TEST_DB")
	if dsn == "" {
		t.Skip("RHIZ0ME_TEST_DB not set; skipping Postgres integration test")
	}
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "0001_probe.sql"),
		[]byte("CREATE TABLE pgmigrate_probe (x INT);"), 0o644); err != nil {
		t.Fatal(err)
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	// Best-effort clean slate so the test is repeatable.
	pool.Exec(ctx, "DROP TABLE IF EXISTS pgmigrate_probe")
	pool.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY)")
	pool.Exec(ctx, "DELETE FROM schema_migrations WHERE version = '0001_probe.sql'")

	if err := Apply(ctx, dsn, dir); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if err := Apply(ctx, dsn, dir); err != nil {
		t.Fatalf("second apply (must be a no-op): %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx,
		"SELECT count(*) FROM schema_migrations WHERE version = '0001_probe.sql'").Scan(&n); err != nil {
		t.Fatalf("ledger query: %v", err)
	}
	if n != 1 {
		t.Fatalf("ledger rows = %d, want 1 (idempotent)", n)
	}
}

// TestApplyNoOpOnBaselinedLedger proves the live-DB safety property: a migration whose
// version is already recorded in the ledger is NOT re-executed (so the first run against an
// already-baselined deployment does nothing). It uses a synthetic migration in a temp dir
// and a uniquely named probe table, so it neither touches a real schema nor depends on (or
// pollutes) ledger state shared with other tests/packages. Skips without RHIZ0ME_TEST_DB.
func TestApplyNoOpOnBaselinedLedger(t *testing.T) {
	dsn := os.Getenv("RHIZ0ME_TEST_DB")
	if dsn == "" {
		t.Skip("RHIZ0ME_TEST_DB not set; skipping Postgres integration test")
	}
	ctx := context.Background()
	dir := t.TempDir()
	const version = "0001_baselined_noop.sql"
	if err := os.WriteFile(filepath.Join(dir, version),
		[]byte("CREATE TABLE pgmigrate_noop_probe (x INT);"), 0o644); err != nil {
		t.Fatal(err)
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	// Simulate a baselined DB: the version is recorded, but its table was never created. A
	// correct Apply must skip it rather than re-run the CREATE TABLE.
	pool.Exec(ctx, "DROP TABLE IF EXISTS pgmigrate_noop_probe")
	pool.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY)")
	if _, err := pool.Exec(ctx,
		"INSERT INTO schema_migrations (version) VALUES ($1) ON CONFLICT DO NOTHING", version); err != nil {
		t.Fatalf("seed ledger: %v", err)
	}

	if err := Apply(ctx, dsn, dir); err != nil {
		t.Fatalf("Apply on a baselined ledger must be a no-op, got: %v", err)
	}

	// The skipped migration's table must NOT exist, proving Apply did not re-run it.
	var exists bool
	if err := pool.QueryRow(ctx,
		"SELECT EXISTS (SELECT FROM information_schema.tables WHERE table_name = 'pgmigrate_noop_probe')").Scan(&exists); err != nil {
		t.Fatalf("table-exists query: %v", err)
	}
	if exists {
		t.Fatal("Apply re-ran a migration whose version was already in the ledger")
	}
}

// TestApplyRollsBackFailedMigrationAndLeavesLedgerUnchanged applies a good migration then a
// failing one (it creates a table, then errors). The good one is recorded; the failing one
// leaves no ledger row and no partial schema. Skips without RHIZ0ME_TEST_DB.
func TestApplyRollsBackFailedMigrationAndLeavesLedgerUnchanged(t *testing.T) {
	dsn := os.Getenv("RHIZ0ME_TEST_DB")
	if dsn == "" {
		t.Skip("RHIZ0ME_TEST_DB not set; skipping Postgres integration test")
	}
	ctx := context.Background()
	dir := t.TempDir()
	const good, bad = "0001_rb_good.sql", "0002_rb_bad.sql"
	for name, sql := range map[string]string{
		good: "CREATE TABLE pgmigrate_rb_good (x INT);",
		bad:  "CREATE TABLE pgmigrate_rb_partial (x INT); SELECT 1/0;",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(sql), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	pool.Exec(ctx, "DROP TABLE IF EXISTS pgmigrate_rb_good, pgmigrate_rb_partial")
	pool.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY)")
	pool.Exec(ctx, "DELETE FROM schema_migrations WHERE version IN ($1, $2)", good, bad)
	t.Cleanup(func() {
		pool.Exec(ctx, "DROP TABLE IF EXISTS pgmigrate_rb_good, pgmigrate_rb_partial")
		pool.Exec(ctx, "DELETE FROM schema_migrations WHERE version IN ($1, $2)", good, bad)
	})

	err = Apply(ctx, dsn, dir)
	if err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("Apply error = %v, want one naming %s", err, bad)
	}

	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	const tbl = "SELECT count(*) FROM information_schema.tables WHERE table_name = $1"
	const led = "SELECT count(*) FROM schema_migrations WHERE version = $1"
	if count(led, good) != 1 || count(tbl, "pgmigrate_rb_good") != 1 {
		t.Fatal("good migration not applied and recorded")
	}
	if count(led, bad) != 0 {
		t.Fatal("failed migration left a ledger row")
	}
	if count(tbl, "pgmigrate_rb_partial") != 0 {
		t.Fatal("failed migration left a partial table (not rolled back)")
	}
}
