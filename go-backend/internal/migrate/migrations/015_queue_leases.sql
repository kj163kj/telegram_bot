ALTER TABLE telegram_update_queue ADD COLUMN group_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE telegram_update_queue ADD COLUMN lease_owner VARCHAR(64) NULL;
ALTER TABLE telegram_update_queue ADD COLUMN lease_until DATETIME NULL;
ALTER TABLE telegram_update_queue ADD KEY idx_queue_group_order (group_id,status,update_id);
UPDATE telegram_update_queue SET group_id=COALESCE(JSON_EXTRACT(payload,'$.message.chat.id'),JSON_EXTRACT(payload,'$.edited_message.chat.id'),JSON_EXTRACT(payload,'$.chat_join_request.chat.id'),JSON_EXTRACT(payload,'$.chat_member.chat.id'),JSON_EXTRACT(payload,'$.my_chat_member.chat.id'),JSON_EXTRACT(payload,'$.callback_query.message.chat.id'),update_id) WHERE group_id=0;
ALTER TABLE bot_message_delete_queue ADD COLUMN status VARCHAR(16) NOT NULL DEFAULT 'pending';
ALTER TABLE bot_message_delete_queue ADD COLUMN lease_owner VARCHAR(64) NULL;
ALTER TABLE bot_message_delete_queue ADD COLUMN lease_until DATETIME NULL;
ALTER TABLE bot_message_delete_queue ADD COLUMN updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP;
