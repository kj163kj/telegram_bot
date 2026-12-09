-- The Telegram chat type of each stored chat: group or supergroup, or
-- unavailable when Telegram no longer shows it to the bot. Channels are not
-- managed. Older rows start empty and the bot fills them in from getChat,
-- removing any that turn out to be channels.
ALTER TABLE `groups` ADD COLUMN chat_type VARCHAR(16) NULL;
