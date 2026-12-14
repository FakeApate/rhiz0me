package sqlite

// Prober-observed runtime state: each node's latest reachability sample
// (`health_samples`), its last-observed port-map config (`node_config`), and its
// last-observed host telemetry (`node_sysinfo`). All three are filled from the
// health check the prober already fetches; none is part of the synced roster.
// See store_sqlite.go for the shared handle and schema.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/sqlite/dbgen"
)

// RecordSample appends a health sample for a node.
func (s *sqliteStore) RecordSample(ctx context.Context, h model.HealthSample) error {
	return s.q.InsertSample(ctx, dbgen.InsertSampleParams{
		NodeID:    h.NodeID,
		CheckedAt: h.CheckedAt,
		Reachable: boolToInt(h.Reachable),
		RttMs:     h.RTTMs,
		Detail:    h.Detail,
	})
}

// LatestSample returns the most recent sample for a node. ok is false when the
// node has never been probed.
func (s *sqliteStore) LatestSample(ctx context.Context, id string) (h model.HealthSample, ok bool, err error) {
	row, err := s.q.LatestSample(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.HealthSample{}, false, nil
	}
	if err != nil {
		return model.HealthSample{}, false, err
	}
	return sampleFromRow(row), true, nil
}

// LatestSamples returns the most recent sample per node, keyed by node id, for
// nodes that have been probed at least once.
func (s *sqliteStore) LatestSamples(ctx context.Context) (map[string]model.HealthSample, error) {
	rows, err := s.q.LatestSamples(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.HealthSample)
	for _, row := range rows {
		h := sampleFromRow(row)
		out[h.NodeID] = h
	}
	return out, nil
}

// sampleFromRow converts a dbgen.HealthSample to model.HealthSample.
func sampleFromRow(row dbgen.HealthSample) model.HealthSample {
	return model.HealthSample{
		NodeID:    row.NodeID,
		CheckedAt: row.CheckedAt,
		Reachable: row.Reachable != 0,
		RTTMs:     row.RttMs,
		Detail:    row.Detail,
	}
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// RecordConfig caches a node's last-observed runtime config (its port map),
// upserting by node id. The prober fills this from the health-check body it
// already fetches; the gateway also refreshes it on a live read.
func (s *sqliteStore) RecordConfig(ctx context.Context, nodeID string, cfg model.NodeConfig) error {
	ports, inventory, err := marshalConfigParts(cfg)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.UpsertConfig(ctx, dbgen.UpsertConfigParams{
		NodeID:        nodeID,
		PortsJson:     ports,
		InventoryJson: inventory,
		ObservedAt:    now,
	})
}

// ConfigFor returns a node's last-observed config. ok is false when none has been
// observed yet (the node has never answered a successful health check).
func (s *sqliteStore) ConfigFor(ctx context.Context, id string) (model.NodeConfig, bool, error) {
	row, err := s.q.GetConfig(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.NodeConfig{}, false, nil
	}
	if err != nil {
		return model.NodeConfig{}, false, err
	}
	return decodeConfig(row.PortsJson, row.InventoryJson)
}

// LatestConfigs returns the last-observed config per node, keyed by node id.
func (s *sqliteStore) LatestConfigs(ctx context.Context) (map[string]model.NodeConfig, error) {
	rows, err := s.q.ListConfigs(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.NodeConfig)
	for _, row := range rows {
		cfg, _, err := decodeConfig(row.PortsJson, row.InventoryJson)
		if err != nil {
			return nil, err
		}
		out[row.NodeID] = cfg
	}
	return out, nil
}

func decodeConfig(portsJSON, inventoryJSON string) (model.NodeConfig, bool, error) {
	var cfg model.NodeConfig
	if err := unmarshalConfigParts(portsJSON, inventoryJSON, &cfg.Ports, &cfg.Inventory); err != nil {
		return model.NodeConfig{}, false, err
	}
	return cfg, true, nil
}

// RecordSysInfo caches a node's last-observed host telemetry, upserting by node
// id. The prober fills this from the health-check body alongside the config.
func (s *sqliteStore) RecordSysInfo(ctx context.Context, nodeID string, si model.SysInfo) error {
	raw, err := json.Marshal(si)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.UpsertSysInfo(ctx, dbgen.UpsertSysInfoParams{
		NodeID:      nodeID,
		SysinfoJson: string(raw),
		ObservedAt:  now,
	})
}

// LatestSysInfo returns the last-observed host telemetry per node, keyed by id,
// for nodes that have reported it at least once.
func (s *sqliteStore) LatestSysInfo(ctx context.Context) (map[string]model.SysInfo, error) {
	rows, err := s.q.ListSysInfo(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.SysInfo)
	for _, row := range rows {
		var si model.SysInfo
		if err := json.Unmarshal([]byte(row.SysinfoJson), &si); err != nil {
			return nil, err
		}
		out[row.NodeID] = si
	}
	return out, nil
}

// SysInfoFor returns one node's last-observed host telemetry. ok is false when the
// node has not reported any yet.
func (s *sqliteStore) SysInfoFor(ctx context.Context, id string) (model.SysInfo, bool, error) {
	raw, err := s.q.GetSysInfo(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.SysInfo{}, false, nil
	}
	if err != nil {
		return model.SysInfo{}, false, err
	}
	var si model.SysInfo
	if err := json.Unmarshal([]byte(raw), &si); err != nil {
		return model.SysInfo{}, false, err
	}
	return si, true, nil
}
