ALTER TABLE group_join_requests ADD COLUMN request_version BIGINT NOT NULL DEFAULT 1;
ALTER TABLE group_join_requests ADD COLUMN request_event_key VARCHAR(255);
ALTER TABLE group_join_requests ADD COLUMN leave_status VARCHAR(32) NOT NULL DEFAULT 'none';
ALTER TABLE group_join_requests ADD COLUMN leave_error TEXT;
ALTER TABLE group_join_requests ADD COLUMN leave_retry_at DATETIME;
ALTER TABLE group_join_requests ADD COLUMN leave_attempts INT NOT NULL DEFAULT 0;
CREATE INDEX idx_guard_leave_retry ON group_join_requests (leave_status,leave_retry_at);
