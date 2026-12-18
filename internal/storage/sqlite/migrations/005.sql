CREATE TABLE IF NOT EXISTS player_emails (
    network_id TEXT NOT NULL,
    player_name TEXT NOT NULL COLLATE BINARY,
    email TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY(network_id, player_name)
);

CREATE TABLE IF NOT EXISTS password_reset_records (
    id TEXT PRIMARY KEY,
    network_id TEXT NOT NULL,
    node_id TEXT NOT NULL,
    player_name TEXT NOT NULL COLLATE BINARY,
    actor_platform TEXT NOT NULL DEFAULT '',
    actor_scope TEXT NOT NULL DEFAULT '',
    actor_id TEXT NOT NULL DEFAULT '',
    delivery_mode TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('success', 'failed')),
    require_force_change INTEGER NOT NULL DEFAULT 0,
    error_code TEXT NOT NULL DEFAULT '',
    message TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    completed_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS password_reset_records_created ON password_reset_records(network_id, created_at);
CREATE INDEX IF NOT EXISTS password_reset_records_player_created ON password_reset_records(network_id, player_name, created_at);
