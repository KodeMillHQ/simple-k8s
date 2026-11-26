INSERT INTO dashboard_permissions (code, description, category) VALUES
    ('clusters:read', 'View registered clusters', 'clusters'),
    ('clusters:manage', 'Register and configure clusters', 'clusters'),
    ('workloads:read', 'View workloads and resources', 'workloads'),
    ('workloads:write', 'Create and update workloads', 'workloads'),
    ('workloads:delete', 'Delete workloads (subject to safety policy)', 'workloads'),
    ('nodes:read', 'View cluster nodes', 'infrastructure'),
    ('nodes:cordon', 'Cordon and uncordon nodes', 'infrastructure'),
    ('rbac:read', 'View K8s RBAC', 'security'),
    ('rbac:manage', 'Manage K8s RBAC', 'security'),
    ('users:read', 'View dashboard users', 'admin'),
    ('users:manage', 'Manage dashboard users and roles', 'admin'),
    ('audit:read', 'View audit logs', 'admin'),
    ('policies:manage', 'Manage safety policies', 'admin'),
    ('exec:pod', 'Execute commands in pods', 'workloads')
ON CONFLICT (code) DO NOTHING;

INSERT INTO dashboard_roles (name, description, is_system) VALUES
    ('viewer', 'Read-only access to workloads and cluster health. Cannot change anything.', true),
    ('operator', 'Day-to-day changes in allowed namespaces. Destructive actions require confirmation.', true),
    ('platform-admin', 'Full dashboard and cluster access. Use sparingly.', true)
ON CONFLICT (name) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM dashboard_roles r, dashboard_permissions p
WHERE r.name = 'viewer' AND p.code IN (
    'clusters:read', 'workloads:read', 'nodes:read', 'rbac:read'
);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM dashboard_roles r, dashboard_permissions p
WHERE r.name = 'operator' AND p.code IN (
    'clusters:read', 'workloads:read', 'workloads:write', 'workloads:delete',
    'nodes:read', 'rbac:read', 'exec:pod'
);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM dashboard_roles r, dashboard_permissions p
WHERE r.name = 'platform-admin';

INSERT INTO safety_policies (name, description, rules, applies_to_roles) VALUES
(
    'junior-guardrails',
    'Blocks cluster-scoped deletes and dangerous resources for viewer/operator.',
    '[
        {"effect":"deny","verbs":["delete","deletecollection"],"resources":["nodes","namespaces","persistentvolumes","storageclasses","clusterroles","clusterrolebindings"],"scope":"cluster"},
        {"effect":"require_confirm","verbs":["delete","deletecollection"],"resources":["*"],"scope":"any"},
        {"effect":"require_confirm","verbs":["update","patch"],"resources":["deployments","statefulsets","daemonsets"],"scope":"any"},
        {"effect":"deny","verbs":["create","update","patch","delete"],"resources":["validatingwebhookconfigurations","mutatingwebhookconfigurations"],"scope":"cluster"}
    ]'::jsonb,
    (SELECT array_agg(id) FROM dashboard_roles WHERE name IN ('viewer', 'operator'))
)
ON CONFLICT (name) DO NOTHING;