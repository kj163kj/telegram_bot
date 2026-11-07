ALTER TABLE admins ADD COLUMN version BIGINT NOT NULL DEFAULT 1;

-- Single-statement triggers also cover account and grant writers outside the API.
-- DROP makes a partially applied migration safe to retry.
DROP TRIGGER IF EXISTS nmverify_admin_edit_version;
CREATE TRIGGER nmverify_admin_edit_version BEFORE UPDATE ON admins
FOR EACH ROW SET NEW.version = OLD.version + (
    NOT (NEW.version <=> OLD.version)
    OR NOT (CAST(NEW.username AS BINARY) <=> CAST(OLD.username AS BINARY))
    OR NOT (CAST(NEW.password_hash AS BINARY) <=> CAST(OLD.password_hash AS BINARY))
    OR NOT (CAST(NEW.role AS BINARY) <=> CAST(OLD.role AS BINARY))
    OR NOT (NEW.telegram_user_id <=> OLD.telegram_user_id)
    OR NOT (CAST(NEW.display_name AS BINARY) <=> CAST(OLD.display_name AS BINARY))
    OR NOT (NEW.active <=> OLD.active)
    OR NOT (NEW.first_login_completed <=> OLD.first_login_completed)
    OR NOT (CAST(NEW.authorization_source AS BINARY) <=> CAST(OLD.authorization_source AS BINARY))
);

DROP TRIGGER IF EXISTS nmverify_admin_grant_insert_version;
CREATE TRIGGER nmverify_admin_grant_insert_version AFTER INSERT ON admin_group_permissions
FOR EACH ROW UPDATE admins SET version=version+1 WHERE id=NEW.admin_id;

DROP TRIGGER IF EXISTS nmverify_admin_grant_delete_version;
CREATE TRIGGER nmverify_admin_grant_delete_version AFTER DELETE ON admin_group_permissions
FOR EACH ROW UPDATE admins SET version=version+1 WHERE id=OLD.admin_id;

DROP TRIGGER IF EXISTS nmverify_admin_grant_update_version;
CREATE TRIGGER nmverify_admin_grant_update_version AFTER UPDATE ON admin_group_permissions
FOR EACH ROW UPDATE admins SET version=version+1 WHERE id IN (OLD.admin_id,NEW.admin_id)
AND (NOT (OLD.admin_id <=> NEW.admin_id) OR NOT (OLD.chat_id <=> NEW.chat_id));

-- Backend grant revocation must invalidate an already-open account editor too.
DROP TRIGGER IF EXISTS nmverify_telegram_grant_insert_version;
CREATE TRIGGER nmverify_telegram_grant_insert_version AFTER INSERT ON group_bot_admins
FOR EACH ROW UPDATE admins SET version=version+1
WHERE authorization_source='telegram' AND telegram_user_id=NEW.user_id;

DROP TRIGGER IF EXISTS nmverify_telegram_grant_delete_version;
CREATE TRIGGER nmverify_telegram_grant_delete_version AFTER DELETE ON group_bot_admins
FOR EACH ROW UPDATE admins SET version=version+1
WHERE authorization_source='telegram' AND telegram_user_id=OLD.user_id;

DROP TRIGGER IF EXISTS nmverify_telegram_grant_update_version;
CREATE TRIGGER nmverify_telegram_grant_update_version AFTER UPDATE ON group_bot_admins
FOR EACH ROW UPDATE admins SET version=version+1
WHERE authorization_source='telegram' AND telegram_user_id IN (OLD.user_id,NEW.user_id)
AND (
    NOT (OLD.user_id <=> NEW.user_id)
    OR NOT (OLD.chat_id <=> NEW.chat_id)
    OR NOT (OLD.active <=> NEW.active)
    OR NOT (OLD.backend_authorized <=> NEW.backend_authorized)
    OR NOT (OLD.telegram_present <=> NEW.telegram_present)
    OR NOT (CAST(OLD.source AS BINARY) <=> CAST(NEW.source AS BINARY))
);
