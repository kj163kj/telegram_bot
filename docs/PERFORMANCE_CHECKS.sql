-- Compare actual plans after loading production-sized data into isolated MySQL.
EXPLAIN FORMAT=JSON
SELECT id FROM telegram_update_queue q
WHERE q.status='pending' AND q.available_at<=UTC_TIMESTAMP()
AND NOT EXISTS (SELECT 1 FROM telegram_update_queue earlier
 WHERE earlier.group_id=q.group_id AND earlier.status IN ('pending','processing')
 AND earlier.update_id<q.update_id)
ORDER BY q.available_at,q.update_id LIMIT 32;

EXPLAIN FORMAT=JSON
SELECT message_id FROM moderation_message_log
WHERE chat_id=-1 AND user_id=1 AND created_at>=UTC_TIMESTAMP()-INTERVAL 48 HOUR
ORDER BY created_at DESC LIMIT 100;

EXPLAIN FORMAT=JSON
SELECT COUNT(DISTINCT message_id) FROM safety_message_events
WHERE chat_id=-1 AND user_id=1 AND created_at>=UTC_TIMESTAMP()-INTERVAL 60 SECOND;

EXPLAIN FORMAT=JSON
SELECT id FROM moderation_reviews
WHERE decision_status='pending' AND decision_retry_at<=UTC_TIMESTAMP()
ORDER BY id LIMIT 25;

-- Sample server-side slow query collection without logging credentials.
SELECT DIGEST_TEXT,COUNT_STAR,SUM_TIMER_WAIT,SUM_ROWS_EXAMINED,SUM_ROWS_SENT
FROM performance_schema.events_statements_summary_by_digest
WHERE SCHEMA_NAME=DATABASE()
ORDER BY SUM_TIMER_WAIT DESC LIMIT 20;
