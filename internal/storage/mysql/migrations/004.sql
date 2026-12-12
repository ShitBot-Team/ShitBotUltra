CREATE TABLE IF NOT EXISTS blacklist (
    network_id VARCHAR(64) NOT NULL,
    player_name VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    player_uuid VARCHAR(64) NOT NULL DEFAULT '',
    reason VARCHAR(512) NOT NULL DEFAULT '',
    platform VARCHAR(32) NOT NULL DEFAULT '',
    scope VARCHAR(64) NOT NULL DEFAULT '',
    user_id VARCHAR(128) NOT NULL DEFAULT '',
    created_at BIGINT NOT NULL,
    PRIMARY KEY(network_id, player_name),
    KEY blacklist_uuid (network_id, player_uuid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
