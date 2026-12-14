package sqlite

// Desired config: the operator's intended port map and inventory list per node
// (`node_desired_config`). Unlike node_config (which caches what the node was last
// *observed* to have), this is what the monitor *wants* the node to have: the
// durable source of truth the node itself cannot keep (it is diskless and boots
// with an empty map). The prober reconciles each reachable node toward it; the
// gateway writes it on every operator edit, so config can be set even while the
// node is offline. See store_sqlite.go for the shared handle and schema.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/sqlite/dbgen"
)

// SetDesired records the operator's intended config (ports + inventory) for a node,
// upserting by id. It bumps updated_at and clears last_error, so a previously-rejected
// desired is retried once the operator has changed it. applied_at/attempted_at are
// left as-is (only the reconcile path moves them).
func (s *sqliteStore) SetDesired(ctx context.Context, nodeID string, cfg model.NodeConfig) error {
	ports, inventory, err := marshalConfigParts(cfg)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.SetDesired(ctx, dbgen.SetDesiredParams{
		NodeID:        nodeID,
		PortsJson:     ports,
		InventoryJson: inventory,
		UpdatedAt:     now,
	})
}

// DesiredConfig returns a node's intended config. ok is false when the operator has
// set none yet (the reconciler then leaves the node alone, no fabricated intent).
func (s *sqliteStore) DesiredConfig(ctx context.Context, id string) (model.DesiredConfig, bool, error) {
	row, err := s.q.GetDesired(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DesiredConfig{}, false, nil
	}
	if err != nil {
		return model.DesiredConfig{}, false, err
	}
	var d model.DesiredConfig
	d.UpdatedAt = row.UpdatedAt
	d.AppliedAt = row.AppliedAt
	d.AttemptedAt = row.AttemptedAt
	d.LastError = row.LastError
	if err := unmarshalConfigParts(row.PortsJson, row.InventoryJson, &d.Ports, &d.Inventory); err != nil {
		return model.DesiredConfig{}, false, err
	}
	return d, true, nil
}

// AllDesired returns the intended config per node, keyed by id, for the list endpoint.
func (s *sqliteStore) AllDesired(ctx context.Context) (map[string]model.DesiredConfig, error) {
	rows, err := s.q.ListDesired(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.DesiredConfig)
	for _, row := range rows {
		var d model.DesiredConfig
		d.UpdatedAt = row.UpdatedAt
		d.AppliedAt = row.AppliedAt
		d.AttemptedAt = row.AttemptedAt
		d.LastError = row.LastError
		if err := unmarshalConfigParts(row.PortsJson, row.InventoryJson, &d.Ports, &d.Inventory); err != nil {
			return nil, err
		}
		out[row.NodeID] = d
	}
	return out, nil
}

// marshalConfigParts serialises a config's ports and inventory for storage,
// normalising nil to an empty JSON map/array so a missing value never lands as the
// literal "null". Shared by the desired-config and observed-config writers.
func marshalConfigParts(cfg model.NodeConfig) (ports, inventory string, err error) {
	p := cfg.Ports
	if p == nil {
		p = map[string]string{}
	}
	inv := cfg.Inventory
	if inv == nil {
		inv = []string{}
	}
	pb, err := json.Marshal(p)
	if err != nil {
		return "", "", err
	}
	ib, err := json.Marshal(inv)
	if err != nil {
		return "", "", err
	}
	return string(pb), string(ib), nil
}

// unmarshalConfigParts is the inverse of marshalConfigParts.
func unmarshalConfigParts(ports, inventory string, p *map[string]string, inv *[]string) error {
	if err := json.Unmarshal([]byte(ports), p); err != nil {
		return err
	}
	return json.Unmarshal([]byte(inventory), inv)
}

// MarkDesiredApplied records that the node accepted the desired config: applied_at and
// attempted_at advance and last_error clears. Called after a successful push (operator
// edit or prober reconcile).
func (s *sqliteStore) MarkDesiredApplied(ctx context.Context, id string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.MarkDesiredApplied(ctx, dbgen.MarkDesiredAppliedParams{
		AppliedAt:   now,
		AttemptedAt: now,
		NodeID:      id,
	})
}

// MarkDesiredError records that the node *rejected* the desired config (a semantic
// failure, not a transient unreachable): attempted_at advances and last_error is set.
// The reconciler then skips this desired until the operator edits it again (which bumps
// updated_at past attempted_at and clears the error), so a bad target cannot spam the
// node and the audit log every probe.
func (s *sqliteStore) MarkDesiredError(ctx context.Context, id, msg string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.MarkDesiredError(ctx, dbgen.MarkDesiredErrorParams{
		AttemptedAt: now,
		LastError:   msg,
		NodeID:      id,
	})
}
