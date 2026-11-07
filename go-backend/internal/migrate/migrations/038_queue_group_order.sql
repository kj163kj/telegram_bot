CREATE TABLE IF NOT EXISTS telegram_queue_group_order (
    group_id BIGINT PRIMARY KEY,
    last_update_id BIGINT NOT NULL DEFAULT 0,
    last_received_at DATETIME NULL,
    epoch_started_at DATETIME NULL
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

INSERT IGNORE INTO telegram_queue_group_order (group_id,last_update_id,last_received_at)
SELECT q.group_id,q.update_id,q.created_at
FROM telegram_update_queue q
JOIN (
    SELECT group_id,MAX(update_id) AS update_id
    FROM telegram_update_queue
    WHERE status IN ('processing','done','failed','needs_review')
    GROUP BY group_id
) started ON started.group_id=q.group_id AND started.update_id=q.update_id;
