-- name: MaxSeq :one
SELECT COALESCE(MAX(seq), 0)::BIGINT FROM nodes;

-- name: InsertNode :exec
INSERT INTO nodes (id, manifest_sha256, seq, lifecycle)
VALUES ($1, $2, $3, $4);

-- name: GetNode :one
SELECT id, manifest_sha256, lifecycle, revoked_at
FROM nodes WHERE id = $1;

-- name: ListNodesSince :many
SELECT seq, id, manifest_sha256, lifecycle, revoked_at
FROM nodes WHERE seq > $1 ORDER BY seq ASC;

-- name: NodeExists :one
SELECT 1 FROM nodes WHERE id = $1;

-- name: RevokeNode :exec
UPDATE nodes SET lifecycle = $1, revoked_at = $2, seq = $3 WHERE id = $4;

-- name: InsertAudit :exec
INSERT INTO audit (ts, node_id, action, detail) VALUES ($1, $2, $3, $4);

-- name: ListAudit :many
SELECT ts, node_id, action, detail
FROM audit WHERE node_id = $1 ORDER BY id ASC;

-- name: InsertOperatorAudit :exec
INSERT INTO audit (ts, operator, action, detail) VALUES ($1, $2, $3, $4);
