ALTER TABLE warning_events ADD COLUMN origin_chat_id BIGINT NULL;
ALTER TABLE warning_revocations ADD COLUMN origin_chat_id BIGINT NULL;
ALTER TABLE moderation_penalties ADD COLUMN origin_chat_id BIGINT NULL;
ALTER TABLE moderation_reviews ADD COLUMN origin_chat_id BIGINT NULL;
