CREATE INDEX idx_questions_chat_active_id ON questions (chat_id, active, id);
CREATE INDEX idx_quiz_tokens_used_expiry ON quiz_tokens (used, expires_at);
CREATE INDEX idx_quiz_tokens_user_chat_state ON quiz_tokens (user_id, chat_id, used, created_at);
CREATE INDEX idx_quiz_logs_chat_time ON quiz_logs (chat_id, created_at);
CREATE INDEX idx_quiz_logs_user_chat_result_time ON quiz_logs (user_id, chat_id, passed, created_at);
