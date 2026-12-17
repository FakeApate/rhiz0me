package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	_ "modernc.org/sqlite"
)

// openTestStore opens an in-memory SQLite store for a test.
func openTestStore(t *testing.T) *sqliteStore {
	t.Helper()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mustCreate(t *testing.T, s *sqliteStore, id string) {
	t.Helper()
	if err := s.Create(context.Background(), model.Node{ID: id, ManifestSHA256: "sha-" + id}); err != nil {
		t.Fatalf("create %s: %v", id, err)
	}
}

func TestCreateAssignsMonotonicSeqAndAudits(t *testing.T) {
	s := openTestStore(t)
	mustCreate(t, s, "a")
	mustCreate(t, s, "b")

	rows, err := s.ListSince(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}
	if rows[0].ID != "a" || rows[1].ID != "b" {
		t.Fatalf("unexpected order: %s, %s", rows[0].ID, rows[1].ID)
	}
	if rows[0].Seq >= rows[1].Seq {
		t.Fatalf("seq not monotonic: %d >= %d", rows[0].Seq, rows[1].Seq)
	}
	for _, r := range rows {
		if r.Lifecycle != model.LifecycleActive {
			t.Errorf("node %s lifecycle = %q, want active", r.ID, r.Lifecycle)
		}
	}

	// A "created" audit row exists per node.
	for _, id := range []string{"a", "b"} {
		entries, err := s.Audit(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Action != "created" {
			t.Fatalf("node %s audit = %+v, want one created entry", id, entries)
		}
	}
}

func TestRevokeFlipsLifecycleKeepsRowBumpsSeqAndAudits(t *testing.T) {
	s := openTestStore(t)
	mustCreate(t, s, "a")
	mustCreate(t, s, "b")

	all, _ := s.ListSince(context.Background(), 0)
	bSeq := all[1].Seq // node b's seq (the current max)

	if err := s.Revoke(context.Background(), "a"); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	// Row is KEPT and flipped.
	n, err := s.Get(context.Background(), "a")
	if err != nil {
		t.Fatalf("revoked node should still exist: %v", err)
	}
	if n.Lifecycle != model.LifecycleRevoked {
		t.Errorf("lifecycle = %q, want revoked", n.Lifecycle)
	}
	if n.RevokedAt == "" {
		t.Error("revoked_at not recorded")
	}

	// seq was bumped past the previous max, so an already-synced monitor sees it.
	delta, err := s.ListSince(context.Background(), bSeq)
	if err != nil {
		t.Fatal(err)
	}
	if len(delta) != 1 || delta[0].ID != "a" {
		t.Fatalf("ListSince(%d) = %+v, want only revoked node a", bSeq, delta)
	}
	if delta[0].Lifecycle != model.LifecycleRevoked {
		t.Errorf("propagated lifecycle = %q, want revoked", delta[0].Lifecycle)
	}
	if delta[0].Seq <= bSeq {
		t.Errorf("revoke seq %d did not advance past %d", delta[0].Seq, bSeq)
	}

	// A "revoked" audit row was appended next to the "created" one.
	entries, err := s.Audit(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Action != "created" || entries[1].Action != "revoked" {
		t.Fatalf("audit = %+v, want created then revoked", entries)
	}
}

func TestRevokeTwiceKeepsTheFirstRevoke(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	mustCreate(t, s, "a")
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

func TestWritesSucceedDuringReads(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			if _, err := s.ListSince(ctx, 0); err != nil {
				t.Errorf("list: %v", err)
				return
			}
		}
	}()
	for i := range 50 {
		mustCreate(t, s, fmt.Sprint("n", i))
	}
	<-done
}

func TestRevokeUnknownNode(t *testing.T) {
	s := openTestStore(t)
	if err := s.Revoke(context.Background(), "ghost"); err != model.ErrNotFound {
		t.Fatalf("revoke unknown = %v, want ErrNotFound", err)
	}
}

func TestApplyMigrationsIdempotentAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/t.db"

	s1, err := New(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	mustCreate(t, s1, "a")
	s1.Close()

	// Reopen: applier must skip the already-applied baseline and keep the row.
	s2, err := New(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { s2.Close() })

	rows, err := s2.ListSince(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "a" {
		t.Fatalf("got %+v after reopen, want one node a", rows)
	}
}

func TestAuditOperatorRecordsRow(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	mustCreate(t, s, "a")
	if err := s.AuditOperator(ctx, "alice", "operator_minted", "pin"); err != nil {
		t.Fatal(err)
	}
	var nodeNull, operator, action, detail string
	err := s.db.QueryRowContext(ctx,
		"SELECT node_id IS NULL, operator, action, detail FROM audit WHERE operator IS NOT NULL").
		Scan(&nodeNull, &operator, &action, &detail)
	if err != nil {
		t.Fatal(err)
	}
	if nodeNull != "1" || operator != "alice" || action != "operator_minted" || detail != "pin" {
		t.Fatalf("row = %q %q %q %q", nodeNull, operator, action, detail)
	}
	e, err := s.Audit(ctx, "a")
	if err != nil || len(e) != 1 || e[0].Action != "created" {
		t.Fatalf("node audit = %+v, %v; want only created", e, err)
	}
}
