ALTER TABLE quiz_tokens
    ADD COLUMN private_message_id BIGINT NULL AFTER group_message_id;
