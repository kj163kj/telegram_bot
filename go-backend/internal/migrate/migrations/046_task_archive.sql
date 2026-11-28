-- Failed and unresolved tasks can be archived: they leave the failed-task
-- list but keep their status and history. An archived action keeps its
-- unknown status, so it is still never sent again automatically.
ALTER TABLE action_ledger ADD COLUMN archived_at DATETIME NULL;
ALTER TABLE telegram_update_queue ADD COLUMN archived_at DATETIME NULL;
ALTER TABLE content_jobs ADD COLUMN archived_at DATETIME NULL;
ALTER TABLE bot_message_delete_queue ADD COLUMN archived_at DATETIME NULL;
ALTER TABLE notification_outbox ADD COLUMN archived_at DATETIME NULL;
ALTER TABLE verification_completions ADD COLUMN archived_at DATETIME NULL;
