package pg

// The Postgres backend (the deployment store: the shared `config` database, reached as
// the `monitor` role). It mirrors the SQLite methods one-for-one over the pgx-generated
// pgdb package; the JSON/model conversion helpers (marshalConfigParts, decodeConfig,
// boolToInt) are local to this package.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/gen"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/pg/pgdb"
)

// pgStore is the Postgres-backed monitor-db handle.
type pgStore struct {
	pool *pgxpool.Pool
	q    *pgdb.Queries
}

// New connects to the Postgres database named by dsn and seeds the singleton
// sync_state row. Migrations are applied out of band by rhiz0me-migrate (see db/), so the
// schema is assumed present. The pool uses the simple query protocol to stay
// pgbouncer-friendly. Credentials, when configured via
// MONITOR_DB_USER_FILE/MONITOR_DB_PASSWORD_FILE, are read from those files rather than the DSN.
func New(dsn string) (*pgStore, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse postgres dsn: %w", err)
	}
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	if err := applyCredFiles(cfg, os.Getenv("MONITOR_DB_USER_FILE"), os.Getenv("MONITOR_DB_PASSWORD_FILE")); err != nil {
		return nil, err
	}
	ctx := context.Background()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	s := &pgStore{pool: pool, q: pgdb.New(pool)}
	if err := s.q.SeedSyncState(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("seed sync_state: %w", err)
	}
	return s, nil
}

// applyCredFiles overrides cfg's user/password from the given files when their paths are
// non-empty. A configured-but-unreadable file is a hard error: a missing secret must
// fail loudly, not silently fall back.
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

// --- sync cursor / health ---

func (s *pgStore) Cursor(ctx context.Context) (int64, error) {
	return s.q.GetCursor(ctx)
}

func (s *pgStore) SyncStatus(ctx context.Context) (model.SyncState, error) {
	row, err := s.q.GetSyncState(ctx)
	if err != nil {
		return model.SyncState{}, err
	}
	return model.SyncState{Cursor: row.Cursor, LastSyncAt: row.LastSyncAt, LastError: row.LastError}, nil
}

func (s *pgStore) SetSyncResult(ctx context.Context, cursor int64, syncErr error) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if syncErr != nil {
		return s.q.SetSyncError(ctx, pgdb.SetSyncErrorParams{LastSyncAt: now, LastError: syncErr.Error()})
	}
	return s.q.SetSyncOK(ctx, pgdb.SetSyncOKParams{Cursor: cursor, LastSyncAt: now})
}

// --- roster ---

func (s *pgStore) UpsertNodes(ctx context.Context, recs []model.NodeRecord) error {
	if len(recs) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	now := time.Now().UTC().Format(time.RFC3339)
	q := s.q.WithTx(tx)
	for _, r := range recs {
		var revokedAt, profile, arch, platform string
		if r.RevokedAt != nil {
			revokedAt = string(*r.RevokedAt)
		}
		if r.Profile != nil {
			profile = string(*r.Profile)
		}
		if r.Arch != nil {
			arch = string(*r.Arch)
		}
		if r.Platform != nil {
			platform = string(*r.Platform)
		}
		if err := q.UpsertNode(ctx, pgdb.UpsertNodeParams{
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
	return tx.Commit(ctx)
}

// pgNodeFromRow converts a pgdb.Node row to a model.NodeRecord, restoring the pointer
// fields that store as empty strings in the NOT NULL columns.
func pgNodeFromRow(n pgdb.Node) model.NodeRecord {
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

func (s *pgStore) ListNodes(ctx context.Context) ([]model.NodeRecord, error) {
	nodes, err := s.q.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	out := []model.NodeRecord{}
	for _, n := range nodes {
		out = append(out, pgNodeFromRow(n))
	}
	return out, nil
}

func (s *pgStore) GetNode(ctx context.Context, id string) (model.NodeRecord, error) {
	n, err := s.q.GetNodeRecord(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.NodeRecord{}, model.ErrNotFound
	}
	if err != nil {
		return model.NodeRecord{}, err
	}
	return pgNodeFromRow(n), nil
}

func (s *pgStore) DeleteNode(ctx context.Context, id string) error {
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

func (s *pgStore) Lifecycles(ctx context.Context) (map[string]string, error) {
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

// --- prober-observed health / config / sysinfo ---

func (s *pgStore) RecordSample(ctx context.Context, h model.HealthSample) error {
	return s.q.InsertSample(ctx, pgdb.InsertSampleParams{
		NodeID:    h.NodeID,
		CheckedAt: h.CheckedAt,
		Reachable: boolToInt(h.Reachable),
		RttMs:     h.RTTMs,
		Detail:    h.Detail,
	})
}

func (s *pgStore) LatestSample(ctx context.Context, id string) (model.HealthSample, bool, error) {
	row, err := s.q.LatestSample(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.HealthSample{}, false, nil
	}
	if err != nil {
		return model.HealthSample{}, false, err
	}
	return model.HealthSample{
		NodeID: row.NodeID, CheckedAt: row.CheckedAt,
		Reachable: row.Reachable != 0, RTTMs: row.RttMs, Detail: row.Detail,
	}, true, nil
}

func (s *pgStore) LatestSamples(ctx context.Context) (map[string]model.HealthSample, error) {
	rows, err := s.q.LatestSamples(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.HealthSample)
	for _, row := range rows {
		out[row.NodeID] = model.HealthSample{
			NodeID: row.NodeID, CheckedAt: row.CheckedAt,
			Reachable: row.Reachable != 0, RTTMs: row.RttMs, Detail: row.Detail,
		}
	}
	return out, nil
}

func (s *pgStore) RecordConfig(ctx context.Context, nodeID string, cfg model.NodeConfig) error {
	ports, inventory, err := marshalConfigParts(cfg)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.UpsertConfig(ctx, pgdb.UpsertConfigParams{
		NodeID: nodeID, PortsJson: ports, InventoryJson: inventory, ObservedAt: now,
	})
}

func (s *pgStore) ConfigFor(ctx context.Context, id string) (model.NodeConfig, bool, error) {
	row, err := s.q.GetConfig(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.NodeConfig{}, false, nil
	}
	if err != nil {
		return model.NodeConfig{}, false, err
	}
	return decodeConfig(row.PortsJson, row.InventoryJson)
}

func (s *pgStore) LatestConfigs(ctx context.Context) (map[string]model.NodeConfig, error) {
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

func (s *pgStore) RecordSysInfo(ctx context.Context, nodeID string, si model.SysInfo) error {
	raw, err := json.Marshal(si)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.UpsertSysInfo(ctx, pgdb.UpsertSysInfoParams{
		NodeID: nodeID, SysinfoJson: string(raw), ObservedAt: now,
	})
}

func (s *pgStore) LatestSysInfo(ctx context.Context) (map[string]model.SysInfo, error) {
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

func (s *pgStore) SysInfoFor(ctx context.Context, id string) (model.SysInfo, bool, error) {
	raw, err := s.q.GetSysInfo(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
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

// --- operator intent (desired config) ---

func (s *pgStore) SetDesired(ctx context.Context, nodeID string, cfg model.NodeConfig) error {
	ports, inventory, err := marshalConfigParts(cfg)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.SetDesired(ctx, pgdb.SetDesiredParams{
		NodeID: nodeID, PortsJson: ports, InventoryJson: inventory, UpdatedAt: now,
	})
}

func (s *pgStore) DesiredConfig(ctx context.Context, id string) (model.DesiredConfig, bool, error) {
	row, err := s.q.GetDesired(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.DesiredConfig{}, false, nil
	}
	if err != nil {
		return model.DesiredConfig{}, false, err
	}
	d := model.DesiredConfig{
		UpdatedAt: row.UpdatedAt, AppliedAt: row.AppliedAt,
		AttemptedAt: row.AttemptedAt, LastError: row.LastError,
	}
	if err := unmarshalConfigParts(row.PortsJson, row.InventoryJson, &d.Ports, &d.Inventory); err != nil {
		return model.DesiredConfig{}, false, err
	}
	return d, true, nil
}

func (s *pgStore) AllDesired(ctx context.Context) (map[string]model.DesiredConfig, error) {
	rows, err := s.q.ListDesired(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.DesiredConfig)
	for _, row := range rows {
		d := model.DesiredConfig{
			UpdatedAt: row.UpdatedAt, AppliedAt: row.AppliedAt,
			AttemptedAt: row.AttemptedAt, LastError: row.LastError,
		}
		if err := unmarshalConfigParts(row.PortsJson, row.InventoryJson, &d.Ports, &d.Inventory); err != nil {
			return nil, err
		}
		out[row.NodeID] = d
	}
	return out, nil
}

func (s *pgStore) MarkDesiredApplied(ctx context.Context, id string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.MarkDesiredApplied(ctx, pgdb.MarkDesiredAppliedParams{
		AppliedAt: now, AttemptedAt: now, NodeID: id,
	})
}

func (s *pgStore) MarkDesiredError(ctx context.Context, id, msg string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	return s.q.MarkDesiredError(ctx, pgdb.MarkDesiredErrorParams{
		AttemptedAt: now, LastError: msg, NodeID: id,
	})
}

// --- audit log ---

func (s *pgStore) RecordEvent(ctx context.Context, ev model.Event) (model.Event, error) {
	if ev.Ts == "" {
		ev.Ts = time.Now().UTC().Format(time.RFC3339)
	}
	if ev.Severity == "" {
		ev.Severity = model.SevInfo
	}
	id, err := s.q.InsertEvent(ctx, pgdb.InsertEventParams{
		Ts: ev.Ts, Type: ev.Type, NodeID: ev.NodeID,
		Severity: ev.Severity, Message: ev.Message, Data: string(ev.Data),
	})
	if err != nil {
		return model.Event{}, err
	}
	ev.ID = id
	return ev, nil
}

func (s *pgStore) ListEvents(ctx context.Context, since int64, limit int) ([]model.Event, int64, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.q.ListEvents(ctx, pgdb.ListEventsParams{ID: since, Limit: int32(limit)})
	if err != nil {
		return nil, since, err
	}
	cursor := since
	events := []model.Event{}
	for _, row := range rows {
		ev := model.Event{
			ID: row.ID, Ts: row.Ts, Type: row.Type,
			NodeID: row.NodeID, Severity: row.Severity, Message: row.Message,
		}
		if row.Data != "" {
			ev.Data = json.RawMessage(row.Data)
		}
		events = append(events, ev)
		cursor = ev.ID
	}
	return events, cursor, nil
}

// --- build history ---

func (s *pgStore) UpsertBuild(ctx context.Context, b model.BuildSummary) error {
	return s.q.UpsertBuild(ctx, pgdb.UpsertBuildParams{
		JobID:      b.JobID,
		NodeID:     b.NodeID,
		State:      b.State,
		StartedAt:  b.StartedAt,
		FinishedAt: b.FinishedAt,
		Error:      b.Error,
	})
}

func (s *pgStore) ListBuilds(ctx context.Context) ([]model.BuildSummary, error) {
	rows, err := s.q.ListBuilds(ctx)
	if err != nil {
		return nil, err
	}
	out := []model.BuildSummary{}
	for _, row := range rows {
		out = append(out, model.BuildSummary{
			JobID: row.JobID, NodeID: row.NodeID, State: row.State,
			StartedAt: row.StartedAt, FinishedAt: row.FinishedAt, Error: row.Error,
		})
	}
	return out, nil
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// marshalConfigParts serialises a config's ports and inventory for storage,
// normalising nil to an empty JSON map/array so a missing value never lands as the
// literal "null".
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

func decodeConfig(portsJSON, inventoryJSON string) (model.NodeConfig, bool, error) {
	var cfg model.NodeConfig
	if err := unmarshalConfigParts(portsJSON, inventoryJSON, &cfg.Ports, &cfg.Inventory); err != nil {
		return model.NodeConfig{}, false, err
	}
	return cfg, true, nil
}
