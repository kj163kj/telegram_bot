ALTER TABLE scheduled_restriction_tasks
    ADD COLUMN release_message TEXT NULL AFTER trigger_message;
