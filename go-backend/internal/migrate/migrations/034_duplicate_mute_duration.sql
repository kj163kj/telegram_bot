INSERT IGNORE INTO settings (`key`,value)
SELECT 'duplicate_ad_mute_minutes',value FROM settings WHERE `key`='observation_mute_minutes';
INSERT IGNORE INTO settings (`key`,value) VALUES ('duplicate_ad_mute_minutes','10');
INSERT IGNORE INTO group_settings (chat_id,`key`,value,is_override)
SELECT chat_id,'duplicate_ad_mute_minutes',value,is_override FROM group_settings WHERE `key`='observation_mute_minutes';
