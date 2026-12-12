CREATE TABLE IF NOT EXISTS task_cursors (
    task_id VARCHAR(128) PRIMARY KEY,
    last_due_at BIGINT NOT NULL,
    last_slot VARCHAR(128) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS task_runs (
    id VARCHAR(128) PRIMARY KEY,
    task_id VARCHAR(64) NOT NULL,
    task_name VARCHAR(255) NOT NULL,
    revision VARCHAR(128) NOT NULL,
    action_kind VARCHAR(64) NOT NULL,
    target_id VARCHAR(128) NOT NULL,
    `trigger` VARCHAR(32) NOT NULL CHECK (`trigger` IN ('scheduled', 'manual')),
    request_key VARCHAR(191) NOT NULL,
    scheduled_at BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    started_at BIGINT NULL,
    finished_at BIGINT NULL,
    status VARCHAR(32) NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'unknown', 'skipped', 'canceled')),
    error_code VARCHAR(128) NOT NULL DEFAULT '',
    message TEXT NOT NULL,
    UNIQUE KEY task_runs_req (task_id, request_key),
    KEY task_runs_created (created_at DESC, id DESC),
    KEY task_runs_task_created (task_id, created_at DESC, id DESC),
    KEY task_runs_unfinished (finished_at, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
