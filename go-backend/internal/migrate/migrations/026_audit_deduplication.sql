ALTER TABLE admin_logs ADD COLUMN audit_key VARCHAR(64) NULL;
CREATE UNIQUE INDEX uq_admin_log_audit ON admin_logs (audit_key);
