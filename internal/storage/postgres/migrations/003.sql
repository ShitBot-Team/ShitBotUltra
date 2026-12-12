ALTER TABLE task_cursors
    ADD COLUMN IF NOT EXISTS last_manual_at BIGINT NOT NULL DEFAULT 0;

UPDATE task_cursors
SET last_manual_at = COALESCE(
    (
        SELECT MAX(task_runs.created_at)
        FROM task_runs
        WHERE task_runs.trigger = 'manual'
          AND task_runs.task_id = substr(task_cursors.task_id, 8)
    ),
    0
)
WHERE task_cursors.task_id LIKE 'manual:%';
