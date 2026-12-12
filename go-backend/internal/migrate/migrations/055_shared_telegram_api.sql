-- The cleanup account and the local Bot API server now share one Telegram
-- app, saved as telegram_api_id and telegram_api_hash in 总设置 -> 系统配置.
-- Its pair comes from the local Bot API settings when both are filled in.
-- Otherwise the api_id comes from the cleanup account and its encrypted
-- api_hash has to be entered once more.
-- The old local_bot_api_id and local_bot_api_hash rows stay until the new bot
-- starts and deletes them: until then the old bot still reads them, and
-- without them it would switch back to the cloud server.
-- (The statement splitter is not comment aware: no semicolons or quotes here.)
INSERT IGNORE INTO settings (`key`, value) VALUES ('telegram_api_id', ''), ('telegram_api_hash', '');

UPDATE settings target
JOIN settings id_row ON id_row.`key` = 'local_bot_api_id'
JOIN settings hash_row ON hash_row.`key` = 'local_bot_api_hash'
SET target.value = IF(target.`key` = 'telegram_api_id', TRIM(id_row.value), TRIM(hash_row.value))
WHERE target.`key` IN ('telegram_api_id', 'telegram_api_hash') AND target.value = ''
  AND TRIM(id_row.value) <> '' AND TRIM(hash_row.value) <> '';

UPDATE settings target
JOIN mtproto_account account ON account.id = 1
SET target.value = CAST(account.api_id AS CHAR)
WHERE target.`key` = 'telegram_api_id' AND target.value = '' AND account.api_id > 0;
