package pg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/store/internal/pg/pgdb"
)

// pgStore persists node records in Postgres (the deployment backend), reached as the
// factory's dedicated role.
type pgStore struct {
	pool *pgxpool.Pool
	q    *pgdb.Queries
}

// New connects to the Postgres database named by dsn. Migrations are applied out
// of band by rhiz0me-migrate (see db/), so the schema is assumed present.
// The pool uses the simple query protocol to stay pgbouncer-friendly. Credentials, when
// configured via RHIZ0ME_DB_USER_FILE/RHIZ0ME_DB_PASSWORD_FILE, are read from those files into the
// pgx config and never placed in an environment variable.
func New(dsn string) (*pgStore, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse postgres dsn: %w", err)
	}
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	if err := applyCredFiles(cfg, os.Getenv("RHIZ0ME_DB_USER_FILE"), os.Getenv("RHIZ0ME_DB_PASSWORD_FILE")); err != nil {
		return nil, err
	}
	ctx := context.Background()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	return &pgStore{pool: pool, q: pgdb.New(pool)}, nil
}

// Pool returns the underlying connection pool (used by tests that need to truncate tables).
func (s *pgStore) Pool() *pgxpool.Pool { return s.pool }

// applyCredFiles overrides cfg's user/password from the given files when their paths
// are non-empty. A configured-but-unreadable file is a hard error: a missing secret
// must fail loudly, not silently fall back.
func applyCredFiles(cfg *pgxpool.Config, userFile, passFile string) error {
	if userFile != "" {
		b, err := os.ReadFile(userFile)
		if err != nil {
			return fmt.Errorf("read db user file: %w", err)
		}
		cfg.ConnConfig.User = strings.TrimSpace(string(b))
	}
	if passFile != "" {
		b, err := os.ReadFile(passFile)
		if err != nil {
			return fmt.Errorf("read db password file: %w", err)
		}
		cfg.ConnConfig.Password = strings.TrimSpace(string(b))
	}
	return nil
}

func (s *pgStore) Close() error { s.pool.Close(); return nil }

// textVal flattens a nullable pg text column to a plain string ("" when null).
func textVal(t pgtype.Text) string {
	if t.Valid {
		return t.String
	}
	return ""
}

// seqLockSQL serializes seq allocation across concurrent Create/Revoke transactions.
// pg_advisory_xact_lock is held until the transaction commits, so the MAX(seq)+1
// read-modify-write cannot interleave: without it two writers can pick the same seq, and
// because the sync cursor is `seq > $1` the second row is then silently skipped on
// incremental sync. The key is an arbitrary constant shared by every seq allocator.
const seqLockSQL = `SELECT pg_advisory_xact_lock(4827342198)`

func (s *pgStore) Create(ctx context.Context, n model.Node) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, seqLockSQL); err != nil {
		return fmt.Errorf("acquire seq lock: %w", err)
	}
	q := s.q.WithTx(tx)
	max, err := q.MaxSeq(ctx)
	if err != nil {
		return err
	}
	if err := q.InsertNode(ctx, pgdb.InsertNodeParams{
		ID:             n.ID,
		ManifestSha256: n.ManifestSHA256,
		Seq:            max + 1,
		Lifecycle:      model.LifecycleActive,
	}); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := q.InsertAudit(ctx, pgdb.InsertAuditParams{
		Ts:     now,
		NodeID: pgtype.Text{String: n.ID, Valid: true},
		Action: "created",
		Detail: "",
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *pgStore) Get(ctx context.Context, id string) (model.Node, error) {
	row, err := s.q.GetNode(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Node{}, model.ErrNotFound
	}
	if err != nil {
		return model.Node{}, err
	}
	return model.Node{
		ID:             row.ID,
		ManifestSHA256: row.ManifestSha256,
		Lifecycle:      row.Lifecycle,
		RevokedAt:      textVal(row.RevokedAt),
	}, nil
}

func (s *pgStore) ListSince(ctx context.Context, since int64) ([]model.NodeSeq, error) {
	rows, err := s.q.ListNodesSince(ctx, since)
	if err != nil {
		return nil, err
	}
	out := []model.NodeSeq{}
	for _, row := range rows {
		out = append(out, model.NodeSeq{
			Node: model.Node{
				ID:             row.ID,
				ManifestSHA256: row.ManifestSha256,
				Lifecycle:      row.Lifecycle,
				RevokedAt:      textVal(row.RevokedAt),
			},
			Seq: row.Seq,
		})
	}
	return out, nil
}

func (s *pgStore) Revoke(ctx context.Context, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, seqLockSQL); err != nil {
		return fmt.Errorf("acquire seq lock: %w", err)
	}
	q := s.q.WithTx(tx)
	node, err := q.GetNode(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.ErrNotFound
	} else if err != nil {
		return err
	}
	if node.Lifecycle == model.LifecycleRevoked {
		return nil // a second revoke keeps the first revoke's time and seq
	}
	max, err := q.MaxSeq(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := q.RevokeNode(ctx, pgdb.RevokeNodeParams{
		Lifecycle: model.LifecycleRevoked,
		RevokedAt: pgtype.Text{String: now, Valid: true},
		Seq:       max + 1,
		ID:        id,
	}); err != nil {
		return err
	}
	if err := q.InsertAudit(ctx, pgdb.InsertAuditParams{
		Ts:     now,
		NodeID: pgtype.Text{String: id, Valid: true},
		Action: "revoked",
		Detail: "",
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *pgStore) AuditOperator(ctx context.Context, name, action, detail string) error {
	return s.q.InsertOperatorAudit(ctx, pgdb.InsertOperatorAuditParams{
		Ts:       time.Now().UTC().Format(time.RFC3339),
		Operator: pgtype.Text{String: name, Valid: true},
		Action:   action,
		Detail:   detail,
	})
}

func (s *pgStore) Audit(ctx context.Context, nodeID string) ([]model.AuditEntry, error) {
	rows, err := s.q.ListAudit(ctx, pgtype.Text{String: nodeID, Valid: true})
	if err != nil {
		return nil, err
	}
	out := []model.AuditEntry{}
	for _, row := range rows {
		out = append(out, model.AuditEntry{
			TS:     row.Ts,
			NodeID: row.NodeID.String,
			Action: row.Action,
			Detail: row.Detail,
		})
	}
	return out, nil
}
