CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- Users and authentication
CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    display_name TEXT NOT NULL,
    is_active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Dashboard roles (platform RBAC)
CREATE TABLE dashboard_roles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    is_system BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Fine-grained dashboard permissions
CREATE TABLE dashboard_permissions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL DEFAULT 'general'
);

CREATE TABLE role_permissions (
    role_id UUID NOT NULL REFERENCES dashboard_roles(id) ON DELETE CASCADE,
    permission_id UUID NOT NULL REFERENCES dashboard_permissions(id) ON DELETE CASCADE,
    PRIMARY KEY (role_id, permission_id)
);

CREATE TABLE user_roles (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id UUID NOT NULL REFERENCES dashboard_roles(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, role_id)
);

-- Registered clusters (kubeconfig contexts)
CREATE TABLE clusters (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    context_name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    is_active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Map dashboard role -> K8s impersonation / SAR profile per cluster
CREATE TABLE cluster_role_bindings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    cluster_id UUID NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
    dashboard_role_id UUID NOT NULL REFERENCES dashboard_roles(id) ON DELETE CASCADE,
    k8s_username TEXT NOT NULL,
    k8s_groups TEXT[] NOT NULL DEFAULT '{}',
  -- optional: namespace scope for junior roles
    allowed_namespaces TEXT[] NOT NULL DEFAULT '{}',
    deny_cluster_scoped BOOLEAN NOT NULL DEFAULT false,
    UNIQUE (cluster_id, dashboard_role_id)
);

-- Safety policies
CREATE TABLE safety_policies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    rules JSONB NOT NULL DEFAULT '[]',
    applies_to_roles UUID[] NOT NULL DEFAULT '{}',
    is_active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Audit trail (mandatory for destructive ops)
CREATE TABLE audit_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    cluster_id UUID REFERENCES clusters(id) ON DELETE SET NULL,
    action TEXT NOT NULL,
    resource TEXT NOT NULL,
    namespace TEXT NOT NULL DEFAULT '',
    request_body JSONB,
    dry_run BOOLEAN NOT NULL DEFAULT false,
    allowed BOOLEAN NOT NULL,
    deny_reason TEXT NOT NULL DEFAULT '',
    k8s_status INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_audit_logs_created ON audit_logs(created_at DESC);
CREATE INDEX idx_audit_logs_user ON audit_logs(user_id);

-- Pending destructive action confirmations
CREATE TABLE pending_confirmations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    cluster_id UUID NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
    token TEXT NOT NULL UNIQUE,
    action_summary TEXT NOT NULL,
    payload JSONB NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);