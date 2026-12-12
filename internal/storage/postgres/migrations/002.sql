CREATE TABLE IF NOT EXISTS task_cursors (
    task_id TEXT PRIMARY KEY,
    last_due_at BIGINT NOT NULL,
    last_slot TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS task_runs (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL,
    task_name TEXT NOT NULL,
    revision TEXT NOT NULL,
    action_kind TEXT NOT NULL,
    target_id TEXT NOT NULL,
    trigger TEXT NOT NULL CHECK (trigger IN ('scheduled', 'manual')),
    request_key TEXT NOT NULL,
    scheduled_at BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    started_at BIGINT,
    finished_at BIGINT,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'unknown', 'skipped', 'canceled')),
    error_code TEXT NOT NULL DEFAULT '',
    message TEXT NOT NULL DEFAULT '',
    UNIQUE (task_id, request_key)
);
CREATE INDEX IF NOT EXISTS task_runs_created ON task_runs(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS task_runs_task_created ON task_runs(task_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS task_runs_unfinished ON task_runs(finished_at, status);
