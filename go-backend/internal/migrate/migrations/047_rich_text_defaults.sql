-- Rich-text message templates: replace values that still equal an old
-- default with the new formatted default. Values an admin changed stay as
-- they are. The bot already sends these templates with parse_mode HTML.

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '👋 <b>你好 {username}</b>', '请点击下方按钮，在 Mini App 中完成入群验证。')
WHERE `key` = 'welcome_message'
  AND value IN ('你好 {username} ，请点击下方按钮进入 Mini App 进行验证！', '你好 {username}，请点击下方按钮进入 Mini App 进行验证！');

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '👋 欢迎 {username} 加入 <b>{group_name}</b>', '请在 <b>{token_expires}</b> 内点击下方按钮，在私聊中完成身份验证。', '<blockquote>超时未完成验证将被封禁 {cooldown}</blockquote>')
WHERE `key` = 'group_welcome_message'
  AND value IN ('你好 {username} 欢迎进入 {group_name} ，请在 {token_expires} 内点击下方按钮在私聊中完成身份验证，否则您将被封禁 {cooldown}。', '你好 {username} 欢迎进入 {group_name}，请在 {token_expires} 内点击下方按钮在私聊中完成身份验证，否则您将被封禁 {cooldown}。');

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '⏳ <b>仍在冷却期</b>', '{username}，请在 <b>{remaining} 分钟</b>后再申请入群。')
WHERE `key` = 'group_cooldown_message'
  AND value IN ('{username} 您仍在冷却期，请等待 {remaining} 分钟后再申请。');

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '👋 <b>成员退群</b>', '{nickname} 已退出群组。', 'ID: {user_id}')
WHERE `key` = 'leave_notice_template'
  AND value IN (CONCAT_WS(CHAR(10), '{nickname} 已退出群组。', 'ID: {user_id}'));

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '✅ <b>验证通过</b>', '欢迎 {username}，现在可以正常聊天了。', 'ID: {user_id}')
WHERE `key` = 'verification_success_group_message'
  AND value IN (CONCAT_WS(CHAR(10), '恭喜您 {username} 验证成功，返回群组即可正常聊天。', 'ID: {user_id}'));

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '✅ <b>验证通过</b>', '{username}，返回群组即可正常聊天。', 'ID: {user_id}')
WHERE `key` = 'verification_success_private_message'
  AND value IN (CONCAT_WS(CHAR(10), '恭喜您 {username} 验证成功，返回群组即可正常聊天。', 'ID: {user_id}'));

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '❌ <b>验证未通过</b>', '{username} 的入群申请已拒绝。', 'ID: {user_id}')
WHERE `key` = 'verification_failure_group_message'
  AND value IN (CONCAT_WS(CHAR(10), '{username} 验证未通过，入群申请已拒绝。', 'ID: {user_id}'));

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '❌ <b>验证未通过</b>', '{username}，请在 <b>{cooldown}</b> 后重新提交入群申请。', 'ID: {user_id}')
WHERE `key` = 'verification_failure_private_message'
  AND value IN (CONCAT_WS(CHAR(10), '{username}，您的验证未通过，请在 {cooldown} 后重新提交入群申请。', 'ID: {user_id}'));

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '⌛ <b>验证超时</b>', '{username} 未在规定时间内完成验证，入群申请已拒绝。', 'ID: {user_id}')
WHERE `key` = 'verification_timeout_group_message'
  AND value IN (CONCAT_WS(CHAR(10), '{username} 未在规定时间内完成验证，入群申请已拒绝。', 'ID: {user_id}'));

UPDATE settings
SET value = CONCAT_WS(CHAR(10), '⌛ <b>验证超时</b>', '{username}，请重新提交入群申请。', 'ID: {user_id}')
WHERE `key` = 'verification_timeout_private_message'
  AND value IN (CONCAT_WS(CHAR(10), '{username}，您的验证已超时，请重新提交入群申请。', 'ID: {user_id}'));

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '👋 <b>你好 {username}</b>', '请点击下方按钮，在 Mini App 中完成入群验证。')
WHERE `key` = 'welcome_message'
  AND value IN ('你好 {username} ，请点击下方按钮进入 Mini App 进行验证！', '你好 {username}，请点击下方按钮进入 Mini App 进行验证！');

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '👋 欢迎 {username} 加入 <b>{group_name}</b>', '请在 <b>{token_expires}</b> 内点击下方按钮，在私聊中完成身份验证。', '<blockquote>超时未完成验证将被封禁 {cooldown}</blockquote>')
WHERE `key` = 'group_welcome_message'
  AND value IN ('你好 {username} 欢迎进入 {group_name} ，请在 {token_expires} 内点击下方按钮在私聊中完成身份验证，否则您将被封禁 {cooldown}。', '你好 {username} 欢迎进入 {group_name}，请在 {token_expires} 内点击下方按钮在私聊中完成身份验证，否则您将被封禁 {cooldown}。');

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '⏳ <b>仍在冷却期</b>', '{username}，请在 <b>{remaining} 分钟</b>后再申请入群。')
WHERE `key` = 'group_cooldown_message'
  AND value IN ('{username} 您仍在冷却期，请等待 {remaining} 分钟后再申请。');

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '👋 <b>成员退群</b>', '{nickname} 已退出群组。', 'ID: {user_id}')
WHERE `key` = 'leave_notice_template'
  AND value IN (CONCAT_WS(CHAR(10), '{nickname} 已退出群组。', 'ID: {user_id}'));

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '✅ <b>验证通过</b>', '欢迎 {username}，现在可以正常聊天了。', 'ID: {user_id}')
WHERE `key` = 'verification_success_group_message'
  AND value IN (CONCAT_WS(CHAR(10), '恭喜您 {username} 验证成功，返回群组即可正常聊天。', 'ID: {user_id}'));

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '✅ <b>验证通过</b>', '{username}，返回群组即可正常聊天。', 'ID: {user_id}')
WHERE `key` = 'verification_success_private_message'
  AND value IN (CONCAT_WS(CHAR(10), '恭喜您 {username} 验证成功，返回群组即可正常聊天。', 'ID: {user_id}'));

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '❌ <b>验证未通过</b>', '{username} 的入群申请已拒绝。', 'ID: {user_id}')
WHERE `key` = 'verification_failure_group_message'
  AND value IN (CONCAT_WS(CHAR(10), '{username} 验证未通过，入群申请已拒绝。', 'ID: {user_id}'));

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '❌ <b>验证未通过</b>', '{username}，请在 <b>{cooldown}</b> 后重新提交入群申请。', 'ID: {user_id}')
WHERE `key` = 'verification_failure_private_message'
  AND value IN (CONCAT_WS(CHAR(10), '{username}，您的验证未通过，请在 {cooldown} 后重新提交入群申请。', 'ID: {user_id}'));

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '⌛ <b>验证超时</b>', '{username} 未在规定时间内完成验证，入群申请已拒绝。', 'ID: {user_id}')
WHERE `key` = 'verification_timeout_group_message'
  AND value IN (CONCAT_WS(CHAR(10), '{username} 未在规定时间内完成验证，入群申请已拒绝。', 'ID: {user_id}'));

UPDATE group_settings
SET value = CONCAT_WS(CHAR(10), '⌛ <b>验证超时</b>', '{username}，请重新提交入群申请。', 'ID: {user_id}')
WHERE `key` = 'verification_timeout_private_message'
  AND value IN (CONCAT_WS(CHAR(10), '{username}，您的验证已超时，请重新提交入群申请。', 'ID: {user_id}'));

UPDATE message_control_settings
SET long_text_reply = CONCAT_WS(CHAR(10), '🗑 <b>已删除超长消息</b>', '用户：{username}', 'ID: {user_id}', '原因：<i>消息超过长度限制</i>')
WHERE long_text_reply = CONCAT_WS(CHAR(10), '已删除用户 {username} 的超长消息', 'ID: {user_id}', '原因：消息超过长度限制');

UPDATE message_control_settings
SET rate_limit_reply = CONCAT_WS(CHAR(10), '🔇 <b>已限制发言</b>', '用户：{username}', 'ID: {user_id}', '时长：<b>{duration}</b>', '原因：<i>发言频率过高</i>')
WHERE rate_limit_reply = CONCAT_WS(CHAR(10), '已限制用户 {username}', 'ID: {user_id}', '时长：{duration}', '原因：发言频率过高');
