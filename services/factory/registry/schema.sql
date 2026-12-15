CREATE TABLE nodes (
    id              TEXT PRIMARY KEY,
    manifest_sha256 TEXT NOT NULL,
    seq             INTEGER,
    lifecycle       TEXT NOT NULL DEFAULT 'active',
    revoked_at      TEXT
);

CREATE TABLE audit (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    ts       TEXT NOT NULL,
    node_id  TEXT,
    operator TEXT,
    action   TEXT NOT NULL,
    detail   TEXT NOT NULL DEFAULT ''
);
