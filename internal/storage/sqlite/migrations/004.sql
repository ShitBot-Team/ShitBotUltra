CREATE TABLE IF NOT EXISTS blacklist (
    network_id TEXT NOT NULL,
    player_name TEXT NOT NULL COLLATE BINARY,
    player_uuid TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    platform TEXT NOT NULL DEFAULT '',
    scope TEXT NOT NULL DEFAULT '',
    user_id TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    PRIMARY KEY(network_id, player_name)
);
CREATE INDEX IF NOT EXISTS blacklist_uuid ON blacklist(network_id, player_uuid);
