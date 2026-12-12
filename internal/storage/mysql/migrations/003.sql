ALTER TABLE task_cursors
    ADD COLUMN last_manual_at BIGINT NOT NULL DEFAULT 0;

UPDATE task_cursors tc
LEFT JOIN (
    SELECT task_id, MAX(created_at) AS max_created
    FROM task_runs
    WHERE `trigger` = 'manual'
    GROUP BY task_id
) r ON r.task_id = SUBSTRING(tc.task_id, 8)
SET tc.last_manual_at = COALESCE(r.max_created, 0)
WHERE tc.task_id LIKE 'manual:%';
