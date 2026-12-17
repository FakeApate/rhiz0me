package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/store/internal/sqlite/dbgen"
	_ "modernc.org/sqlite"
)

// sqliteStore persists node records in a SQLite database (the fallback backend). The
// generated files live on disk under the data root; the store records the manifest
// digest, and the file location is derived from the data root and the id.
type sqliteStore struct {
	db *sql.DB
	q  *dbgen.Queries
}

// New opens (or creates) the SQLite database at path and applies any pending
// embedded migrations.
func New(path string) (*sqliteStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One connection serializes all access: a commit while another connection reads fails
	// with "database is locked", and an in-memory database stays one database.
	db.SetMaxOpenConns(1)
	if err := applyMigrations(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	return &sqliteStore{db: db, q: dbgen.New(db)}, nil
}

func (s *sqliteStore) Close() error { return s.db.Close() }

// nextSeq allocates the next monotonic seq within the transaction.
func nextSeq(ctx context.Context, q *dbgen.Queries) (int64, error) {
	max, err := q.MaxSeq(ctx)
	if err != nil {
		return 0, err
	}
	return max + 1, nil
}

func (s *sqliteStore) Create(ctx context.Context, n model.Node) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	seq, err := nextSeq(ctx, q)
	if err != nil {
		return err
	}
	if err := q.InsertNode(ctx, dbgen.InsertNodeParams{
		ID:             n.ID,
		ManifestSha256: n.ManifestSHA256,
		Seq:            sql.NullInt64{Int64: seq, Valid: true},
		Lifecycle:      model.LifecycleActive,
	}); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := q.InsertAudit(ctx, dbgen.InsertAuditParams{
		Ts:     now,
		NodeID: sql.NullString{String: n.ID, Valid: true},
		Action: "created",
		Detail: "",
	}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *sqliteStore) Get(ctx context.Context, id string) (model.Node, error) {
	row, err := s.q.GetNode(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Node{}, model.ErrNotFound
	}
	if err != nil {
		return model.Node{}, err
	}
	return model.Node{
		ID:             row.ID,
		ManifestSHA256: row.ManifestSha256,
		Lifecycle:      row.Lifecycle,
		RevokedAt:      row.RevokedAt.String,
	}, nil
}

func (s *sqliteStore) ListSince(ctx context.Context, since int64) ([]model.NodeSeq, error) {
	rows, err := s.q.ListNodesSince(ctx, sql.NullInt64{Int64: since, Valid: true})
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
				RevokedAt:      row.RevokedAt.String,
			},
			Seq: row.Seq.Int64,
		})
	}
	return out, nil
}

func (s *sqliteStore) Revoke(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	node, err := q.GetNode(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ErrNotFound
	}
	if err != nil {
		return err
	}
	if node.Lifecycle == model.LifecycleRevoked {
		return nil // a second revoke keeps the first revoke's time and seq
	}
	seq, err := nextSeq(ctx, q)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := q.RevokeNode(ctx, dbgen.RevokeNodeParams{
		Lifecycle: model.LifecycleRevoked,
		RevokedAt: sql.NullString{String: now, Valid: true},
		Seq:       sql.NullInt64{Int64: seq, Valid: true},
		ID:        id,
	}); err != nil {
		return err
	}
	if err := q.InsertAudit(ctx, dbgen.InsertAuditParams{
		Ts:     now,
		NodeID: sql.NullString{String: id, Valid: true},
		Action: "revoked",
		Detail: "",
	}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *sqliteStore) AuditOperator(ctx context.Context, name, action, detail string) error {
	return s.q.InsertOperatorAudit(ctx, dbgen.InsertOperatorAuditParams{
		Ts:       time.Now().UTC().Format(time.RFC3339),
		Operator: sql.NullString{String: name, Valid: true},
		Action:   action,
		Detail:   detail,
	})
}

func (s *sqliteStore) Audit(ctx context.Context, nodeID string) ([]model.AuditEntry, error) {
	rows, err := s.q.ListAudit(ctx, sql.NullString{String: nodeID, Valid: true})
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
