package pg

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	"github.com/fakeapate/rhiz0me/services/internal/pgmigrate"
)

// openTestPG opens a pgStore against RHIZ0ME_TEST_DB, skipping when it is unset so the
// default `go test ./...` stays green without a database. It truncates the tables
// before each test (the suite runs serially), so the developer must point
// RHIZ0ME_TEST_DB at a throwaway database, never a real one.
func openTestPG(t *testing.T) *pgStore {
	t.Helper()
	dsn := os.Getenv("RHIZ0ME_TEST_DB")
	if dsn == "" {
		t.Skip("RHIZ0ME_TEST_DB not set; skipping Postgres integration tests")
	}
	if err := pgmigrate.Apply(context.Background(), dsn, "../../../../../../../db/trust/migrations"); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}
	s, err := New(dsn)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.pool.Exec(context.Background(), "TRUNCATE nodes, audit RESTART IDENTITY"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return s
}

func mustCreatePG(t *testing.T, s *pgStore, id string) {
	t.Helper()
	if err := s.Create(context.Background(), model.Node{ID: id, ManifestSHA256: "sha-" + id}); err != nil {
		t.Fatalf("create %s: %v", id, err)
	}
}

func TestPGCreateAssignsSeqAndAudits(t *testing.T) {
	s := openTestPG(t)
	ctx := context.Background()
	mustCreatePG(t, s, "a")
	mustCreatePG(t, s, "b")

	rows, err := s.ListSince(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != "a" || rows[1].ID != "b" {
		t.Fatalf("unexpected rows: %+v", rows)
	}
	if rows[0].Seq >= rows[1].Seq {
		t.Fatalf("seq not monotonic: %d >= %d", rows[0].Seq, rows[1].Seq)
	}
	for _, id := range []string{"a", "b"} {
		e, err := s.Audit(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(e) != 1 || e[0].Action != "created" {
			t.Fatalf("node %s audit = %+v, want one created", id, e)
		}
	}
}

func TestPGRevokeFlipsKeepsBumpsAudits(t *testing.T) {
	s := openTestPG(t)
	ctx := context.Background()
	mustCreatePG(t, s, "a")
	mustCreatePG(t, s, "b")
	all, _ := s.ListSince(ctx, 0)
	bSeq := all[1].Seq

	if err := s.Revoke(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	n, err := s.Get(ctx, "a")
	if err != nil {
		t.Fatalf("revoked node should still exist: %v", err)
	}
	if n.Lifecycle != model.LifecycleRevoked || n.RevokedAt == "" {
		t.Fatalf("revoke not applied: %+v", n)
	}
	delta, err := s.ListSince(ctx, bSeq)
	if err != nil {
		t.Fatal(err)
	}
	if len(delta) != 1 || delta[0].ID != "a" || delta[0].Seq <= bSeq {
		t.Fatalf("revoke not propagated: %+v", delta)
	}
	e, _ := s.Audit(ctx, "a")
	if len(e) != 2 || e[0].Action != "created" || e[1].Action != "revoked" {
		t.Fatalf("audit = %+v, want created then revoked", e)
	}
}

func TestPGRevokeTwiceKeepsTheFirstRevoke(t *testing.T) {
	s := openTestPG(t)
	ctx := context.Background()
	mustCreatePG(t, s, "a")
	if err := s.Revoke(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	first, _ := s.Get(ctx, "a")
	before, _ := s.ListSince(ctx, 0)
	if err := s.Revoke(ctx, "a"); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	again, _ := s.Get(ctx, "a")
	after, _ := s.ListSince(ctx, 0)
	if again.RevokedAt != first.RevokedAt || after[0].Seq != before[0].Seq {
		t.Fatalf("second revoke changed the node: %+v seq %d, was %+v seq %d", again, after[0].Seq, first, before[0].Seq)
	}
	if e, _ := s.Audit(ctx, "a"); len(e) != 2 {
		t.Fatalf("audit = %+v, want created and one revoked", e)
	}
}

func TestPGRevokeUnknown(t *testing.T) {
	s := openTestPG(t)
	if err := s.Revoke(context.Background(), "ghost"); err != model.ErrNotFound {
		t.Fatalf("revoke unknown = %v, want ErrNotFound", err)
	}
}

func TestPGGetUnknown(t *testing.T) {
	s := openTestPG(t)
	if _, err := s.Get(context.Background(), "ghost"); err != model.ErrNotFound {
		t.Fatalf("get unknown = %v, want ErrNotFound", err)
	}
}

// TestPGConcurrentWritesUniqueSeq hammers Create and Revoke concurrently and asserts
// every row still has a distinct seq. Without the advisory lock that serializes seq
// allocation, two writers can read the same MAX(seq) and both write max+1, producing a
// duplicate seq that makes incremental sync (seq > cursor) silently skip a row.
func TestPGConcurrentWritesUniqueSeq(t *testing.T) {
	s := openTestPG(t)
	ctx := context.Background()

	const n = 12
	for i := 0; i < n; i++ {
		mustCreatePG(t, s, fmt.Sprintf("pre-%d", i))
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2*n)
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			errs <- s.Create(ctx, model.Node{ID: fmt.Sprintf("new-%d", i), ManifestSHA256: "x"})
		}(i)
		go func(i int) {
			defer wg.Done()
			errs <- s.Revoke(ctx, fmt.Sprintf("pre-%d", i))
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent write: %v", err)
		}
	}

	rows, err := s.ListSince(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[int64]string, len(rows))
	for _, r := range rows {
		if prev, dup := seen[r.Seq]; dup {
			t.Fatalf("duplicate seq %d shared by %s and %s", r.Seq, prev, r.ID)
		}
		seen[r.Seq] = r.ID
	}
}

func TestPGAuditOperatorRecordsRow(t *testing.T) {
	s := openTestPG(t)
	ctx := context.Background()
	mustCreatePG(t, s, "a")
	if err := s.AuditOperator(ctx, "alice", "operator_minted", "pin"); err != nil {
		t.Fatal(err)
	}
	var nodeNull bool
	var operator, action, detail string
	err := s.pool.QueryRow(ctx,
		"SELECT node_id IS NULL, operator, action, detail FROM audit WHERE operator IS NOT NULL").
		Scan(&nodeNull, &operator, &action, &detail)
	if err != nil {
		t.Fatal(err)
	}
	if !nodeNull || operator != "alice" || action != "operator_minted" || detail != "pin" {
		t.Fatalf("row = %v %q %q %q", nodeNull, operator, action, detail)
	}
	e, err := s.Audit(ctx, "a")
	if err != nil || len(e) != 1 || e[0].Action != "created" {
		t.Fatalf("node audit = %+v, %v; want only created", e, err)
	}
}
