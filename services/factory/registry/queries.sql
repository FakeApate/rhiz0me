-- name: MaxSeq :one
SELECT CAST(COALESCE(MAX(seq), 0) AS INTEGER) FROM nodes;

-- name: InsertNode :exec
INSERT INTO nodes (id, manifest_sha256, seq, lifecycle)
VALUES (?, ?, ?, ?);

-- name: GetNode :one
SELECT id, manifest_sha256, lifecycle, revoked_at
FROM nodes WHERE id = ?;

-- name: ListNodesSince :many
SELECT seq, id, manifest_sha256, lifecycle, revoked_at
FROM nodes WHERE seq > ? ORDER BY seq ASC;

-- name: NodeExists :one
SELECT 1 FROM nodes WHERE id = ?;

-- name: RevokeNode :exec
UPDATE nodes SET lifecycle = ?, revoked_at = ?, seq = ? WHERE id = ?;

-- name: InsertAudit :exec
INSERT INTO audit (ts, node_id, action, detail) VALUES (?, ?, ?, ?);

-- name: ListAudit :many
SELECT ts, node_id, action, detail
FROM audit WHERE node_id = ? ORDER BY id ASC;

-- name: InsertOperatorAudit :exec
INSERT INTO audit (ts, operator, action, detail) VALUES (?, ?, ?, ?);
