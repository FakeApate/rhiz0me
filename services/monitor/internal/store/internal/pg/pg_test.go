package pg

// pg_test.go: integration tests for the Postgres backend. These run only when
// RHIZ0ME_TEST_DB is set to a throwaway Postgres DSN; they are skipped otherwise.
//
// Because this file is in package pg (not package pg_test), it has access to the
// unexported pgStore type. The truncateForTest helper lives here, compiled
// only into the test binary, never into the production binary, and is never added to
// store_pg.go.

import (
	"context"
	"os"
	"testing"

	"github.com/fakeapate/rhiz0me/services/internal/pgmigrate"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/storetest"
)

// truncateForTest wipes every monitor table and re-seeds the sync_state singleton
// against a throwaway database. It is only compiled into test binaries.
func truncateForTest(ctx context.Context, s *pgStore) error {
	if _, err := s.pool.Exec(ctx,
		`TRUNCATE nodes, sync_state, health_samples, node_config, node_desired_config, node_sysinfo, events, builds RESTART IDENTITY`); err != nil {
		return err
	}
	return s.q.SeedSyncState(ctx)
}

func TestPgStoreContracts(t *testing.T) {
	dsn := os.Getenv("RHIZ0ME_TEST_DB")
	if dsn == "" {
		t.Skip("RHIZ0ME_TEST_DB not set; skipping Postgres integration tests")
	}

	ctx := context.Background()
	if err := pgmigrate.Apply(ctx, dsn, "../../../../../../db/config/migrations"); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}

	s, err := New(dsn)
	if err != nil {
		t.Fatalf("open pg store: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	storetest.RunContractTests(t, s, func(ctx context.Context) error {
		return truncateForTest(ctx, s)
	})
}
