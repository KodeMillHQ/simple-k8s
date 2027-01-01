package auth

import (
	"context"
	"log"

	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

type Permission struct {
	Code        string `json:"code"`
	Description string `json:"description"`
	Category    string `json:"category"`
}

// Catalog is the static list of dashboard permissions. A role holding "*"
// (or "<category>:*") implicitly gets every matching permission.
var Catalog = []Permission{
	{"clusters:read", "View registered clusters", "clusters"},
	{"clusters:manage", "Register and configure clusters", "clusters"},
	{"workloads:read", "View workloads and resources", "workloads"},
	{"workloads:write", "Create and update workloads", "workloads"},
	{"workloads:delete", "Delete workloads (subject to safety policy)", "workloads"},
	{"exec:pod", "Execute commands in pods", "workloads"},
	{"nodes:read", "View cluster nodes", "infrastructure"},
	{"nodes:cordon", "Cordon and uncordon nodes", "infrastructure"},
	{"rbac:read", "View K8s RBAC", "security"},
	{"rbac:manage", "Manage K8s RBAC", "security"},
	{"repos:read", "View connected Git repositories", "gitops"},
	{"repos:manage", "Connect, edit and remove Git repositories", "gitops"},
	{"apps:read", "View applications, events and logs", "gitops"},
	{"apps:sync", "Sync and refresh applications", "gitops"},
	{"apps:manage", "Create, edit, delete applications; rollback", "gitops"},
	{"users:read", "View dashboard users", "admin"},
	{"users:manage", "Manage dashboard users, roles and tokens", "admin"},
	{"audit:read", "View audit logs", "admin"},
	{"policies:manage", "Manage safety policies", "admin"},
	{"changes:approve", "Approve or reject changes other people ask for", "admin"},
}

// AppPermissions are the permissions that can be granted per application.
var AppPermissions = map[string]bool{"apps:read": true, "apps:sync": true, "apps:manage": true}

func ValidPermission(code string) bool {
	if code == "*" {
		return true
	}
	if len(code) > 2 && code[len(code)-2:] == ":*" {
		for _, p := range Catalog {
			if p.Category == code[:len(code)-2] {
				return true
			}
		}
		return false
	}
	for _, p := range Catalog {
		if p.Code == code {
			return true
		}
	}
	return false
}

func permMatch(held, want string) bool {
	if held == "*" || held == want {
		return true
	}
	if len(held) > 2 && held[len(held)-2:] == ":*" {
		prefix := held[:len(held)-1] // "apps:"
		return len(want) >= len(prefix) && want[:len(prefix)] == prefix
	}
	return false
}

type roleSeed struct {
	name, desc string
	perms      []string
}

var defaultRoles = []roleSeed{
	{"viewer", "Read-only access to workloads, apps and cluster health. Cannot change anything.",
		[]string{"clusters:read", "workloads:read", "nodes:read", "rbac:read", "repos:read", "apps:read"}},
	{"operator", "Day-to-day changes in allowed namespaces; can sync apps. Destructive actions require confirmation.",
		[]string{"clusters:read", "workloads:read", "workloads:write", "workloads:delete", "nodes:read", "rbac:read", "exec:pod", "repos:read", "apps:read", "apps:sync"}},
	{"platform-admin", "Full dashboard and cluster access. Use sparingly.", []string{"*"}},
}

// Seed creates the built-in roles and the junior-guardrails policy when absent.
func Seed(ctx context.Context, st *kstore.Store) error {
	for _, r := range defaultRoles {
		if _, ok := st.Roles.Get(r.name); ok {
			continue
		}
		if _, err := st.Roles.Create(ctx, r.name, models.RoleSpec{Description: r.desc, IsSystem: true, Permissions: r.perms}); err != nil && !kstore.IsAlreadyExists(err) {
			return err
		}
		log.Printf("seeded role %s", r.name)
	}
	if _, ok := st.Policies.Get("junior-guardrails"); !ok {
		_, err := st.Policies.Create(ctx, "junior-guardrails", models.PolicySpec{
			Description:    "Blocks cluster-scoped deletes and dangerous resources for viewer/operator.",
			AppliesToRoles: []string{"viewer", "operator"},
			IsActive:       true,
			Rules: []models.SafetyRule{
				{Effect: "deny", Verbs: []string{"delete", "deletecollection"}, Resources: []string{"nodes", "namespaces", "persistentvolumes", "storageclasses", "clusterroles", "clusterrolebindings"}, Scope: "cluster"},
				{Effect: "require_confirm", Verbs: []string{"delete", "deletecollection"}, Resources: []string{"*"}, Scope: "any"},
				{Effect: "require_confirm", Verbs: []string{"update", "patch"}, Resources: []string{"deployments", "statefulsets", "daemonsets"}, Scope: "any"},
				{Effect: "deny", Verbs: []string{"create", "update", "patch", "delete"}, Resources: []string{"validatingwebhookconfigurations", "mutatingwebhookconfigurations"}, Scope: "cluster"},
			},
		})
		if err != nil && !kstore.IsAlreadyExists(err) {
			return err
		}
	}
	return nil
}
