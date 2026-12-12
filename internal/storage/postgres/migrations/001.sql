CREATE TABLE IF NOT EXISTS metadata (
    key TEXT PRIMARY KEY,
    value BIGINT NOT NULL
);
INSERT INTO metadata(key, value) VALUES ('bindings_revision', 0) ON CONFLICT DO NOTHING;

CREATE TABLE IF NOT EXISTS bindings (
    network_id TEXT NOT NULL,
    player_name TEXT NOT NULL,
    player_uuid TEXT NOT NULL DEFAULT '',
    identity_mode TEXT NOT NULL,
    platform TEXT NOT NULL DEFAULT '',
    scope TEXT NOT NULL DEFAULT '',
    user_id TEXT NOT NULL DEFAULT '',
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY(network_id, player_name),
    CHECK ((platform = '' AND scope = '' AND user_id = '') OR (platform <> '' AND scope <> '' AND user_id <> ''))
);
CREATE UNIQUE INDEX IF NOT EXISTS binding_uuid ON bindings(network_id, player_uuid) WHERE player_uuid <> '' AND identity_mode <> 'offline';
CREATE INDEX IF NOT EXISTS binding_owner ON bindings(network_id, platform, scope, user_id);

CREATE TABLE IF NOT EXISTS bind_codes (
    network_id TEXT NOT NULL,
    player_name TEXT NOT NULL,
    player_uuid TEXT NOT NULL,
    identity_mode TEXT NOT NULL,
    code_hash BYTEA NOT NULL,
    salt TEXT NOT NULL,
    expires_at BIGINT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(network_id, player_name)
);
CREATE TABLE IF NOT EXISTS bind_attempts (
    network_id TEXT NOT NULL,
    actor_key TEXT NOT NULL,
    attempts INTEGER NOT NULL,
    expires_at BIGINT NOT NULL,
    PRIMARY KEY(network_id, actor_key)
);
CREATE INDEX IF NOT EXISTS bind_code_expiry ON bind_codes(expires_at);
CREATE INDEX IF NOT EXISTS bind_attempt_expiry ON bind_attempts(expires_at);

CREATE TABLE IF NOT EXISTS bridge_cursors (
    node_id TEXT NOT NULL,
    boot_id TEXT NOT NULL,
    sequence BIGINT NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY(node_id, boot_id)
);
CREATE TABLE IF NOT EXISTS consumed_events (
    source TEXT NOT NULL,
    event_id TEXT NOT NULL,
    expires_at BIGINT NOT NULL,
    PRIMARY KEY(source, event_id)
);
CREATE INDEX IF NOT EXISTS consumed_event_expiry ON consumed_events(expires_at);

CREATE TABLE IF NOT EXISTS player_stats (
    network_id TEXT NOT NULL,
    player_name TEXT NOT NULL,
    player_uuid TEXT NOT NULL DEFAULT '',
    identity_mode TEXT NOT NULL,
    total_seconds BIGINT NOT NULL DEFAULT 0,
    session_started_at BIGINT,
    last_seen_at BIGINT NOT NULL,
    node_id TEXT NOT NULL,
    boot_id TEXT NOT NULL,
    PRIMARY KEY(network_id, player_name)
);
CREATE TABLE IF NOT EXISTS inventory_snapshots (
    network_id TEXT NOT NULL,
    server_id TEXT NOT NULL,
    player_name TEXT NOT NULL,
    player_uuid TEXT NOT NULL,
    identity_mode TEXT NOT NULL,
    captured_at BIGINT NOT NULL,
    format_version INTEGER NOT NULL,
    payload BYTEA NOT NULL,
    PRIMARY KEY(network_id, server_id, player_name)
);
CREATE INDEX IF NOT EXISTS inventory_expiry ON inventory_snapshots(captured_at);

CREATE TABLE IF NOT EXISTS import_jobs (
    id TEXT PRIMARY KEY,
    digest TEXT NOT NULL,
    report BYTEA NOT NULL,
    created_at BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS import_digest ON import_jobs(digest);
