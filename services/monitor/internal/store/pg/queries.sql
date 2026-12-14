-- sync_state
-- name: GetCursor :one
SELECT cursor FROM sync_state WHERE id = 1;
-- name: GetSyncState :one
SELECT cursor, last_sync_at, last_error FROM sync_state WHERE id = 1;
-- name: SetSyncError :exec
UPDATE sync_state SET last_sync_at = $1, last_error = $2 WHERE id = 1;
-- name: SetSyncOK :exec
UPDATE sync_state SET cursor = $1, last_sync_at = $2, last_error = '' WHERE id = 1;
-- name: SeedSyncState :exec
INSERT INTO sync_state (id, cursor) VALUES (1, 0) ON CONFLICT (id) DO NOTHING;

-- nodes (roster)
-- name: UpsertNode :exec
INSERT INTO nodes
    (id, onion_url, mgmt_port, control_path, manifest_sha256, binary_sha256,
     contract_version, lifecycle, minted_at, revoked_at, profile, arch, platform, synced_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT(id) DO UPDATE SET
    onion_url        = excluded.onion_url,
    mgmt_port        = excluded.mgmt_port,
    control_path     = excluded.control_path,
    manifest_sha256  = excluded.manifest_sha256,
    binary_sha256    = excluded.binary_sha256,
    contract_version = excluded.contract_version,
    lifecycle        = excluded.lifecycle,
    minted_at        = excluded.minted_at,
    revoked_at       = excluded.revoked_at,
    profile          = excluded.profile,
    arch             = excluded.arch,
    platform         = excluded.platform,
    synced_at        = excluded.synced_at;
-- name: ListNodes :many
SELECT id, onion_url, mgmt_port, control_path, manifest_sha256, binary_sha256,
       contract_version, lifecycle, minted_at, revoked_at, profile, arch, platform, synced_at
FROM nodes ORDER BY synced_at DESC, id ASC;
-- name: GetNodeRecord :one
SELECT id, onion_url, mgmt_port, control_path, manifest_sha256, binary_sha256,
       contract_version, lifecycle, minted_at, revoked_at, profile, arch, platform, synced_at
FROM nodes WHERE id = $1;
-- name: DeleteNode :execrows
DELETE FROM nodes WHERE id = $1;
-- name: ListLifecycles :many
SELECT id, lifecycle FROM nodes;

-- health_samples
-- name: InsertSample :exec
INSERT INTO health_samples (node_id, checked_at, reachable, rtt_ms, detail)
VALUES ($1, $2, $3, $4, $5);
-- name: LatestSample :one
SELECT node_id, checked_at, reachable, rtt_ms, detail
FROM health_samples WHERE node_id = $1 ORDER BY id DESC LIMIT 1;
-- name: LatestSamples :many
SELECT node_id, checked_at, reachable, rtt_ms, detail
FROM health_samples
WHERE id IN (SELECT MAX(id) FROM health_samples GROUP BY node_id);

-- node_config
-- name: UpsertConfig :exec
INSERT INTO node_config (node_id, ports_json, inventory_json, observed_at) VALUES ($1, $2, $3, $4)
ON CONFLICT(node_id) DO UPDATE SET
    ports_json     = excluded.ports_json,
    inventory_json = excluded.inventory_json,
    observed_at    = excluded.observed_at;
-- name: GetConfig :one
SELECT ports_json, inventory_json FROM node_config WHERE node_id = $1;
-- name: ListConfigs :many
SELECT node_id, ports_json, inventory_json FROM node_config;
-- name: DeleteConfig :exec
DELETE FROM node_config WHERE node_id = $1;

-- node_desired_config
-- name: SetDesired :exec
INSERT INTO node_desired_config (node_id, ports_json, inventory_json, updated_at) VALUES ($1, $2, $3, $4)
ON CONFLICT(node_id) DO UPDATE SET
    ports_json      = excluded.ports_json,
    inventory_json  = excluded.inventory_json,
    updated_at      = excluded.updated_at,
    last_error      = '';
-- name: GetDesired :one
SELECT ports_json, inventory_json, updated_at, applied_at, attempted_at, last_error
FROM node_desired_config WHERE node_id = $1;
-- name: ListDesired :many
SELECT node_id, ports_json, inventory_json, updated_at, applied_at, attempted_at, last_error
FROM node_desired_config;
-- name: MarkDesiredApplied :exec
UPDATE node_desired_config SET applied_at = $1, attempted_at = $2, last_error = '' WHERE node_id = $3;
-- name: MarkDesiredError :exec
UPDATE node_desired_config SET attempted_at = $1, last_error = $2 WHERE node_id = $3;
-- name: DeleteDesired :exec
DELETE FROM node_desired_config WHERE node_id = $1;

-- node_sysinfo
-- name: UpsertSysInfo :exec
INSERT INTO node_sysinfo (node_id, sysinfo_json, observed_at) VALUES ($1, $2, $3)
ON CONFLICT(node_id) DO UPDATE SET
    sysinfo_json = excluded.sysinfo_json,
    observed_at  = excluded.observed_at;
-- name: GetSysInfo :one
SELECT sysinfo_json FROM node_sysinfo WHERE node_id = $1;
-- name: ListSysInfo :many
SELECT node_id, sysinfo_json FROM node_sysinfo;

-- events
-- name: InsertEvent :one
INSERT INTO events (ts, type, node_id, severity, message, data)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id;
-- name: ListEvents :many
SELECT id, ts, type, node_id, severity, message, data
FROM events WHERE id > $1 ORDER BY id ASC LIMIT $2;

-- builds
-- name: UpsertBuild :exec
INSERT INTO builds (job_id, node_id, state, started_at, finished_at, error)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT(job_id) DO UPDATE SET
    node_id     = excluded.node_id,
    state       = excluded.state,
    started_at  = excluded.started_at,
    finished_at = excluded.finished_at,
    error       = excluded.error;
-- name: ListBuilds :many
SELECT job_id, node_id, state, started_at, finished_at, error
FROM builds ORDER BY started_at DESC, job_id DESC;
