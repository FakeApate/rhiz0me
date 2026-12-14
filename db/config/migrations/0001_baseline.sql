CREATE TABLE nodes (
    id               TEXT PRIMARY KEY,
    onion_url        TEXT NOT NULL,
    mgmt_port        BIGINT NOT NULL DEFAULT 0,
    control_path     TEXT NOT NULL,
    manifest_sha256  TEXT NOT NULL,
    binary_sha256    TEXT NOT NULL,
    contract_version BIGINT NOT NULL,
    lifecycle        TEXT NOT NULL,
    minted_at        TEXT NOT NULL,
    revoked_at       TEXT NOT NULL DEFAULT '',
    profile          TEXT NOT NULL DEFAULT '',
    arch             TEXT NOT NULL DEFAULT '',
    platform         TEXT NOT NULL DEFAULT '',
    synced_at        TEXT NOT NULL
);

CREATE TABLE sync_state (
    id           BIGINT PRIMARY KEY CHECK (id = 1),
    cursor       BIGINT NOT NULL DEFAULT 0,
    last_sync_at TEXT NOT NULL DEFAULT '',
    last_error   TEXT NOT NULL DEFAULT ''
);

-- id is an explicit identity (Postgres has no rowid): LatestSample(s) order/group by it.
CREATE TABLE health_samples (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    node_id    TEXT NOT NULL,
    checked_at TEXT NOT NULL,
    reachable  BIGINT NOT NULL,
    rtt_ms     BIGINT NOT NULL,
    detail     TEXT NOT NULL
);
CREATE INDEX idx_health_node ON health_samples (node_id);

CREATE TABLE node_config (
    node_id        TEXT PRIMARY KEY,
    ports_json     TEXT NOT NULL,
    inventory_json TEXT NOT NULL DEFAULT '[]',
    observed_at    TEXT NOT NULL
);

CREATE TABLE node_desired_config (
    node_id         TEXT PRIMARY KEY,
    ports_json      TEXT NOT NULL,
    inventory_json  TEXT NOT NULL DEFAULT '[]',
    updated_at      TEXT NOT NULL,
    applied_at      TEXT NOT NULL DEFAULT '',
    attempted_at    TEXT NOT NULL DEFAULT '',
    last_error      TEXT NOT NULL DEFAULT ''
);

CREATE TABLE node_sysinfo (
    node_id      TEXT PRIMARY KEY,
    sysinfo_json TEXT NOT NULL,
    observed_at  TEXT NOT NULL
);

CREATE TABLE events (
    id       BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ts       TEXT NOT NULL,
    type     TEXT NOT NULL,
    node_id  TEXT NOT NULL DEFAULT '',
    severity TEXT NOT NULL,
    message  TEXT NOT NULL,
    data     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_events_node ON events (node_id);

CREATE TABLE builds (
    job_id      TEXT PRIMARY KEY,
    node_id     TEXT NOT NULL,
    state       TEXT NOT NULL,
    started_at  TEXT NOT NULL,
    finished_at TEXT NOT NULL DEFAULT '',
    error       TEXT NOT NULL DEFAULT ''
);
