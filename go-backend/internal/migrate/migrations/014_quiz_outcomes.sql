ALTER TABLE quiz_logs ADD COLUMN verification_token VARCHAR(64) NULL;
ALTER TABLE quiz_logs ADD UNIQUE KEY uq_quiz_log_token (verification_token);
ALTER TABLE quiz_tokens ADD COLUMN submitted_answers JSON NULL;
ALTER TABLE quiz_tokens ADD COLUMN outcome_json JSON NULL;
