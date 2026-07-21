UPDATE keyword_replies
SET parse_mode = 'HTML'
WHERE parse_mode IS NULL OR parse_mode = '' OR parse_mode = 'none';

UPDATE settings
SET value = CONCAT('恭喜您 {username} 验证成功，返回群组即可正常聊天。', CHAR(10), 'ID: {user_id}')
WHERE `key` IN ('verification_success_group_message', 'verification_success_private_message')
  AND value = '恭喜您验证成功，返回群组即可正常聊天';

UPDATE group_settings
SET value = CONCAT('恭喜您 {username} 验证成功，返回群组即可正常聊天。', CHAR(10), 'ID: {user_id}')
WHERE `key` IN ('verification_success_group_message', 'verification_success_private_message')
  AND value = '恭喜您验证成功，返回群组即可正常聊天';

UPDATE settings
SET value = CONCAT('{username} 验证未通过，入群申请已拒绝。', CHAR(10), 'ID: {user_id}')
WHERE `key` = 'verification_failure_group_message'
  AND value = '{username} 验证未通过，入群申请已拒绝。';

UPDATE group_settings
SET value = CONCAT('{username} 验证未通过，入群申请已拒绝。', CHAR(10), 'ID: {user_id}')
WHERE `key` = 'verification_failure_group_message'
  AND value = '{username} 验证未通过，入群申请已拒绝。';

UPDATE settings
SET value = CONCAT('{username}，您的验证未通过，请在 {cooldown} 后重新提交入群申请。', CHAR(10), 'ID: {user_id}')
WHERE `key` = 'verification_failure_private_message'
  AND value IN (
    '您的验证未通过，请在 {cooldown} 后重新提交入群申请。',
    '您的验证未通过，请在 {cooldown}后重新提交入群申请。'
  );

UPDATE group_settings
SET value = CONCAT('{username}，您的验证未通过，请在 {cooldown} 后重新提交入群申请。', CHAR(10), 'ID: {user_id}')
WHERE `key` = 'verification_failure_private_message'
  AND value IN (
    '您的验证未通过，请在 {cooldown} 后重新提交入群申请。',
    '您的验证未通过，请在 {cooldown}后重新提交入群申请。'
  );

UPDATE settings
SET value = CONCAT('{username} 未在规定时间内完成验证，入群申请已拒绝。', CHAR(10), 'ID: {user_id}')
WHERE `key` = 'verification_timeout_group_message'
  AND value = '{username} 未在规定时间内完成验证，入群申请已拒绝。';

UPDATE group_settings
SET value = CONCAT('{username} 未在规定时间内完成验证，入群申请已拒绝。', CHAR(10), 'ID: {user_id}')
WHERE `key` = 'verification_timeout_group_message'
  AND value = '{username} 未在规定时间内完成验证，入群申请已拒绝。';

UPDATE settings
SET value = CONCAT('{username}，您的验证已超时，请重新提交入群申请。', CHAR(10), 'ID: {user_id}')
WHERE `key` = 'verification_timeout_private_message'
  AND value = '您的验证已超时，请重新提交入群申请。';

UPDATE group_settings
SET value = CONCAT('{username}，您的验证已超时，请重新提交入群申请。', CHAR(10), 'ID: {user_id}')
WHERE `key` = 'verification_timeout_private_message'
  AND value = '您的验证已超时，请重新提交入群申请。';
