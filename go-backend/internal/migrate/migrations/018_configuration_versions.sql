CREATE TABLE IF NOT EXISTS configuration_versions (
    resource VARCHAR(128) PRIMARY KEY,version BIGINT NOT NULL DEFAULT 0
) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
INSERT IGNORE INTO configuration_versions (resource,version) VALUES ('settings',0);
ALTER TABLE group_settings ADD COLUMN is_override TINYINT NOT NULL DEFAULT 0;
UPDATE group_settings g LEFT JOIN settings s ON s.`key`=g.`key`
SET g.is_override=1
WHERE s.`key` IS NULL OR CAST(g.value AS BINARY)<>CAST(s.value AS BINARY);
