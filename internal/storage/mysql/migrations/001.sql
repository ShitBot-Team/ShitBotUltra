CREATE TABLE IF NOT EXISTS metadata (
    `key` VARCHAR(64) PRIMARY KEY,
    value BIGINT NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
INSERT IGNORE INTO metadata(`key`, value) VALUES ('bindings_revision', 0);

CREATE TABLE IF NOT EXISTS bindings (
    network_id VARCHAR(64) NOT NULL,
    player_name VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    player_uuid VARCHAR(64) NOT NULL DEFAULT '',
    identity_mode VARCHAR(32) NOT NULL,
    online_uuid VARCHAR(64) GENERATED ALWAYS AS (CASE WHEN identity_mode <> 'offline' AND player_uuid <> '' THEN player_uuid ELSE NULL END) VIRTUAL,
    platform VARCHAR(32) NOT NULL DEFAULT '',
    scope VARCHAR(64) NOT NULL DEFAULT '',
    user_id VARCHAR(128) NOT NULL DEFAULT '',
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY(network_id, player_name),
    UNIQUE KEY binding_uuid (network_id, online_uuid),
    KEY binding_owner (network_id, platform, scope, user_id),
    CHECK ((platform = '' AND scope = '' AND user_id = '') OR (platform <> '' AND scope <> '' AND user_id <> ''))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS bind_codes (
    network_id VARCHAR(64) NOT NULL,
    player_name VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    player_uuid VARCHAR(64) NOT NULL,
    identity_mode VARCHAR(32) NOT NULL,
    code_hash VARBINARY(64) NOT NULL,
    salt VARCHAR(128) NOT NULL,
    expires_at BIGINT NOT NULL,
    attempts INT NOT NULL DEFAULT 0,
    PRIMARY KEY(network_id, player_name),
    KEY bind_code_expiry (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS bind_attempts (
    network_id VARCHAR(64) NOT NULL,
    actor_key VARCHAR(191) NOT NULL,
    attempts INT NOT NULL,
    expires_at BIGINT NOT NULL,
    PRIMARY KEY(network_id, actor_key),
    KEY bind_attempt_expiry (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS bridge_cursors (
    node_id VARCHAR(64) NOT NULL,
    boot_id VARCHAR(128) NOT NULL,
    sequence BIGINT UNSIGNED NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY(node_id, boot_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS consumed_events (
    source VARCHAR(128) NOT NULL,
    event_id VARCHAR(191) NOT NULL,
    expires_at BIGINT NOT NULL,
    PRIMARY KEY(source, event_id),
    KEY consumed_event_expiry (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS player_stats (
    network_id VARCHAR(64) NOT NULL,
    player_name VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    player_uuid VARCHAR(64) NOT NULL DEFAULT '',
    identity_mode VARCHAR(32) NOT NULL,
    total_seconds BIGINT NOT NULL DEFAULT 0,
    session_started_at BIGINT NULL,
    last_seen_at BIGINT NOT NULL,
    node_id VARCHAR(64) NOT NULL,
    boot_id VARCHAR(128) NOT NULL,
    PRIMARY KEY(network_id, player_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS inventory_snapshots (
    network_id VARCHAR(64) NOT NULL,
    server_id VARCHAR(64) NOT NULL,
    player_name VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    player_uuid VARCHAR(64) NOT NULL,
    identity_mode VARCHAR(32) NOT NULL,
    captured_at BIGINT NOT NULL,
    format_version INT NOT NULL,
    payload LONGBLOB NOT NULL,
    PRIMARY KEY(network_id, server_id, player_name),
    KEY inventory_expiry (captured_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS import_jobs (
    id VARCHAR(128) PRIMARY KEY,
    digest VARCHAR(128) NOT NULL,
    report LONGBLOB NOT NULL,
    created_at BIGINT NOT NULL,
    KEY import_digest (digest)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
