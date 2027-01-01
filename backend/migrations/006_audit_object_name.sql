-- Name of the object an audited action touched ("which deployment?").
-- Older rows keep an empty name.
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS object_name TEXT NOT NULL DEFAULT '';
