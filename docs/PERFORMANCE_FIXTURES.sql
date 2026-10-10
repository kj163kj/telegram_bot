-- Run only against an isolated MySQL 8 database with migrations applied.
-- Temporary tables vanish when this connection exits; no application rows change.
CREATE TEMPORARY TABLE perf_numbers (n INT PRIMARY KEY);
-- MySQL cannot reopen a temporary table, so use independent derived constants.
INSERT INTO perf_numbers
WITH digits AS (SELECT 0 n UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3
 UNION ALL SELECT 4 UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7
 UNION ALL SELECT 8 UNION ALL SELECT 9)
SELECT a.n+b.n*10+c.n*100+d.n*1000+e.n*10000
FROM digits a CROSS JOIN digits b CROSS JOIN digits c CROSS JOIN digits d CROSS JOIN digits e;
CREATE TEMPORARY TABLE perf_messages LIKE moderation_message_log;
INSERT INTO perf_messages(chat_id,user_id,message_id,created_at)
SELECT -1-MOD(n,100),1+MOD(FLOOR(n/100),100),n+1,
 UTC_TIMESTAMP()-INTERVAL FLOOR(n/100) MINUTE FROM perf_numbers;
SELECT 'Message history: 100000 rows, indexed lookup' AS scenario;
EXPLAIN ANALYZE SELECT message_id FROM perf_messages
WHERE chat_id=-1 AND user_id=1 AND created_at>=UTC_TIMESTAMP()-INTERVAL 48 HOUR
ORDER BY created_at DESC LIMIT 100;
SELECT 'Message history: same lookup with member/time indexes disabled' AS scenario;
EXPLAIN ANALYZE SELECT message_id FROM perf_messages
IGNORE INDEX(idx_moderation_message_user_time,idx_moderation_message_user_id,uniq_moderation_message)
WHERE chat_id=-1 AND user_id=1 AND created_at>=UTC_TIMESTAMP()-INTERVAL 48 HOUR
ORDER BY created_at DESC LIMIT 100;
CREATE TEMPORARY TABLE perf_safety LIKE safety_message_events;
INSERT INTO perf_safety(event_key,chat_id,user_id,message_id,fingerprint,created_at)
SELECT CONCAT('perf:',n),-1-MOD(n,100),1+MOD(FLOOR(n/100),100),n+1,
 SHA2(CONCAT('content:',MOD(n,500)),256),UTC_TIMESTAMP()-INTERVAL MOD(n,3600) SECOND
FROM perf_numbers;
SELECT 'Safety rate: 100000 rows' AS scenario;
EXPLAIN ANALYZE SELECT COUNT(DISTINCT message_id) FROM perf_safety
WHERE chat_id=-1 AND user_id=1 AND created_at>=UTC_TIMESTAMP()-INTERVAL 60 SECOND;
