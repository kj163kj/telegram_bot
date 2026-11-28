-- One model may be marked as the backup. The bot tries the active (primary)
-- model first and falls back to the backup when the primary fails, is
-- circuit-broken or has used its daily budget. Existing models start as
-- non-backup, so behaviour is unchanged until an owner picks a backup.
ALTER TABLE ai_models ADD COLUMN backup TINYINT NOT NULL DEFAULT 0;
