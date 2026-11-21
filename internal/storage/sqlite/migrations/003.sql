-- Keep the manual-action cooldown across Core restarts.
ALTER TABLE task_cursors
    ADD COLUMN last_manual_at INTEGER NOT NULL DEFAULT 0;

-- Schema 2 stored the request timestamp in last_due_at. Recover the server-side
-- acceptance time from retained run records so an upgrade does not reset a
-- cooldown that is still active.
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
