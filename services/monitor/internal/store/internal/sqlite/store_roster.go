package sqlite

// Roster accessors: the `nodes` table, the mirrored provisioning records synced
// from the registry seam. See store_sqlite.go for the shared handle and schema.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/gen"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/sqlite/dbgen"
)

// UpsertNodes writes records to the mirror, inserting new ids and updating
// existing ones, in a single transaction. SyncedAt is stamped now.
func (s *sqliteStore) UpsertNodes(ctx context.Context, recs []model.NodeRecord) error {
	if len(recs) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	q := s.q.WithTx(tx)
	for _, r := range recs {
		// revoked_at, profile and arch are pointers on the wire (absent while active, or
		// when the record carries no profile/arch); persist as the empty string so the
		// NOT NULL columns stay simple.
		var revokedAt string
		if r.RevokedAt != nil {
			revokedAt = string(*r.RevokedAt)
		}
		var profile string
		if r.Profile != nil {
			profile = string(*r.Profile)
		}
		var arch string
		if r.Arch != nil {
			arch = string(*r.Arch)
		}
		var platform string
		if r.Platform != nil {
			platform = string(*r.Platform)
		}
		if err := q.UpsertNode(ctx, dbgen.UpsertNodeParams{
			ID:              string(r.ID),
			OnionUrl:        string(r.OnionURL),
			MgmtPort:        int64(r.MgmtPort),
			ControlPath:     r.ControlPath,
			ManifestSha256:  string(r.ManifestSHA256),
			BinarySha256:    string(r.BinarySHA256),
			ContractVersion: int64(r.ContractVersion),
			Lifecycle:       string(r.Lifecycle),
			MintedAt:        string(r.MintedAt),
			RevokedAt:       revokedAt,
			Profile:         profile,
			Arch:            arch,
			Platform:        platform,
			SyncedAt:        now,
		}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// nodeFromRow converts a dbgen.Node row to a model.NodeRecord, restoring the
// pointer fields that store as empty strings in the NOT NULL columns.
func nodeFromRow(n dbgen.Node) model.NodeRecord {
	r := model.NodeRecord{}
	r.ID = gen.Uuid(n.ID)
	r.OnionURL = gen.OnionURL(n.OnionUrl)
	r.MgmtPort = int(n.MgmtPort)
	r.ControlPath = n.ControlPath
	r.ManifestSHA256 = gen.SHA256Hex(n.ManifestSha256)
	r.BinarySHA256 = gen.SHA256Hex(n.BinarySha256)
	r.ContractVersion = int(n.ContractVersion)
	r.Lifecycle = gen.ProvisioningRecordLifecycle(n.Lifecycle)
	r.MintedAt = gen.Rfc3339(n.MintedAt)
	r.SyncedAt = n.SyncedAt
	// Mirror the wire shape: an active node carries no revoked_at (nil pointer), a
	// pre-profile node carries no profile, and a pre-arch node carries no arch.
	if n.RevokedAt != "" {
		rt := gen.Rfc3339(n.RevokedAt)
		r.RevokedAt = &rt
	}
	if n.Profile != "" {
		p := gen.ProvisioningRecordProfile(n.Profile)
		r.Profile = &p
	}
	if n.Arch != "" {
		a := gen.ProvisioningRecordArch(n.Arch)
		r.Arch = &a
	}
	if n.Platform != "" {
		pl := gen.ProvisioningRecordPlatform(n.Platform)
		r.Platform = &pl
	}
	return r
}

// ListNodes returns every mirrored node, newest sync first.
func (s *sqliteStore) ListNodes(ctx context.Context) ([]model.NodeRecord, error) {
	nodes, err := s.q.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	out := []model.NodeRecord{}
	for _, n := range nodes {
		out = append(out, nodeFromRow(n))
	}
	return out, nil
}

// GetNode returns one mirrored node by id, or ErrNotFound.
func (s *sqliteStore) GetNode(ctx context.Context, id string) (model.NodeRecord, error) {
	n, err := s.q.GetNodeRecord(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.NodeRecord{}, model.ErrNotFound
	}
	if err != nil {
		return model.NodeRecord{}, err
	}
	return nodeFromRow(n), nil
}

// DeleteNode removes a node from the mirror. It returns model.ErrNotFound when the id
// is not present.
func (s *sqliteStore) DeleteNode(ctx context.Context, id string) error {
	n, err := s.q.DeleteNode(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return model.ErrNotFound
	}
	// Best-effort: drop the cached + desired config so a re-minted id never inherits
	// stale state. Health samples are left to age out on their own.
	_ = s.q.DeleteConfig(ctx, id)
	_ = s.q.DeleteDesired(ctx, id)
	return nil
}

// Lifecycles returns the current lifecycle string for each mirrored node, keyed by
// id. Used by the syncer to detect active->revoked transitions before it upserts
// the incoming records.
func (s *sqliteStore) Lifecycles(ctx context.Context) (map[string]string, error) {
	rows, err := s.q.ListLifecycles(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	for _, row := range rows {
		out[row.ID] = row.Lifecycle
	}
	return out, nil
}
