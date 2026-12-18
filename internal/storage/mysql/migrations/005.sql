CREATE TABLE IF NOT EXISTS player_emails (
    network_id VARCHAR(64) NOT NULL,
    player_name VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    email VARCHAR(255) NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY(network_id, player_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS password_reset_records (
    id VARCHAR(128) PRIMARY KEY,
    network_id VARCHAR(64) NOT NULL,
    node_id VARCHAR(64) NOT NULL,
    player_name VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    actor_platform VARCHAR(32) NOT NULL DEFAULT '',
    actor_scope VARCHAR(64) NOT NULL DEFAULT '',
    actor_id VARCHAR(128) NOT NULL DEFAULT '',
    delivery_mode VARCHAR(32) NOT NULL DEFAULT '',
    status VARCHAR(32) NOT NULL CHECK (status IN ('success', 'failed')),
    require_force_change BOOLEAN NOT NULL DEFAULT 0,
    error_code VARCHAR(128) NOT NULL DEFAULT '',
    message TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    completed_at BIGINT NOT NULL,
    KEY password_reset_records_created (network_id, created_at),
    KEY password_reset_records_player_created (network_id, player_name, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
