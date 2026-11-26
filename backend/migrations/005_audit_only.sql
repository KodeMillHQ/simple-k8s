-- Postgres is now the long-term audit store only. Users, roles, clusters,
-- bindings, policies, repos and apps live in Kubernetes CRDs (k8seditor.io).
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_user_id_fkey;
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_cluster_id_fkey;
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS user_email TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS cluster_name TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS actor TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_audit_logs_actor ON audit_logs(actor);

DROP TABLE IF EXISTS pending_confirmations CASCADE;
DROP TABLE IF EXISTS oauth_states CASCADE;
DROP TABLE IF EXISTS system_settings CASCADE;
DROP TABLE IF EXISTS user_roles CASCADE;
DROP TABLE IF EXISTS role_permissions CASCADE;
DROP TABLE IF EXISTS dashboard_permissions CASCADE;
DROP TABLE IF EXISTS cluster_role_bindings CASCADE;
DROP TABLE IF EXISTS safety_policies CASCADE;
DROP TABLE IF EXISTS dashboard_roles CASCADE;
DROP TABLE IF EXISTS clusters CASCADE;
DROP TABLE IF EXISTS users CASCADE;
