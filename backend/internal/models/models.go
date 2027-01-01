package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// User is the authenticated principal (a person or an API token).
type User struct {
	ID             uuid.UUID           `json:"id"`
	Email          string              `json:"email"`
	DisplayName    string              `json:"display_name"`
	PasswordHash   string              `json:"-"`
	IsActive       bool                `json:"is_active"`
	Roles          []string            `json:"roles"`
	Permissions    []string            `json:"permissions"`
	Groups         []string            `json:"groups,omitempty"`
	AppPermissions map[string][]string `json:"app_permissions,omitempty"`
	IsToken        bool                `json:"is_token,omitempty"`
}

// ---- CRD specs (group k8seditor.io/v1) ----

type AppGrant struct {
	App  string `json:"app"`
	Role string `json:"role"`
}

type UserSpec struct {
	Email       string     `json:"email"`
	DisplayName string     `json:"display_name"`
	IsActive    bool       `json:"is_active"`
	Roles       []string   `json:"roles"`
	Groups      []string   `json:"groups,omitempty"`
	AppGrants   []AppGrant `json:"app_grants,omitempty"`
	OIDCIssuer  string     `json:"oidc_issuer,omitempty"`
	OIDCSub     string     `json:"oidc_sub,omitempty"`
}

type RoleSpec struct {
	Description string   `json:"description"`
	IsSystem    bool     `json:"is_system"`
	Permissions []string `json:"permissions"`
	OIDCGroups  []string `json:"oidc_groups,omitempty"`
}

type TokenSpec struct {
	Name      string   `json:"name"`
	Owner     string   `json:"owner"` // email of the creator
	Roles     []string `json:"roles"`
	TokenHash string   `json:"token_hash"` // sha256 hex; plaintext is shown once
	ExpiresAt string   `json:"expires_at,omitempty"`
}

type ClusterSpec struct {
	Server      string `json:"server,omitempty"` // shown for clusters added with stored credentials
	Name        string `json:"name"`
	ContextName string `json:"context_name"`
	Description string `json:"description"`
	IsActive    bool   `json:"is_active"`
}

type BindingSpec struct {
	Cluster           string   `json:"cluster"` // cluster CR name
	Role              string   `json:"role"`    // role CR name
	K8sUsername       string   `json:"k8s_username"`
	K8sGroups         []string `json:"k8s_groups"`
	AllowedNamespaces []string `json:"allowed_namespaces"`
	DenyClusterScoped bool     `json:"deny_cluster_scoped"`
}

type PolicySpec struct {
	Description    string       `json:"description"`
	Rules          []SafetyRule `json:"rules"`
	AppliesToRoles []string     `json:"applies_to_roles"` // role names
	// Advice sets manifest checks (see package advice) to off, warn or block.
	Advice   map[string]string `json:"advice,omitempty"`
	IsActive bool              `json:"is_active"`
}

// ChangeRequestSpec is a change someone asked another person to approve. It is
// written once; only the status changes afterwards.
type ChangeRequestSpec struct {
	RequesterID    string          `json:"requester_id"`
	RequesterEmail string          `json:"requester_email"`
	Cluster        string          `json:"cluster"` // cluster CR name
	Reason         string          `json:"reason"`
	Type           string          `json:"type"` // action | apply
	Action         json.RawMessage `json:"action,omitempty"`
	Apply          *ChangeApply    `json:"apply,omitempty"`
}

// ChangeApply is a manifest to apply. It never contains Secrets.
type ChangeApply struct {
	YAML             string `json:"yaml"`
	Indexes          []int  `json:"indexes"`
	DefaultNamespace string `json:"default_namespace"`
}

type ChangeRequestStatus struct {
	State     string `json:"state"` // Pending | Running | Applied | Failed | Rejected | Cancelled
	DecidedBy string `json:"decided_by,omitempty"`
	DecidedAt string `json:"decided_at,omitempty"`
	Comment   string `json:"comment,omitempty"`
	Result    string `json:"result,omitempty"`
}

type Cluster struct {
	ID uuid.UUID `json:"id"`
	// Slug is the stable identifier (resource name) used by apps and bindings;
	// Name is the display name and can be renamed freely.
	Slug        string `json:"slug"`
	Source      string `json:"source"` // kubeconfig | stored (credentials kept as a Secret)
	Server      string `json:"server,omitempty"`
	Name        string `json:"name"`
	ContextName string `json:"context_name"`
	Description string `json:"description"`
	IsActive    bool   `json:"is_active"`
}

type ClusterRoleBinding struct {
	ClusterID         uuid.UUID `json:"cluster_id"`
	DashboardRoleID   uuid.UUID `json:"dashboard_role_id"`
	DashboardRoleName string    `json:"dashboard_role_name"`
	K8sUsername       string    `json:"k8s_username"`
	K8sGroups         []string  `json:"k8s_groups"`
	AllowedNamespaces []string  `json:"allowed_namespaces"`
	DenyClusterScoped bool      `json:"deny_cluster_scoped"`
}

type SafetyRule struct {
	Effect    string   `json:"effect"` // deny, require_confirm, allow
	Verbs     []string `json:"verbs"`
	Resources []string `json:"resources"`
	Scope     string   `json:"scope"` // cluster, namespaced, any
}

// ---- GitOps ----

// CredentialSpec is a reusable repository credential. The secret material
// (token/password, SSH key, passphrase, known_hosts) lives in a Secret.
type CredentialSpec struct {
	Type                string `json:"type"` // https | ssh
	Username            string `json:"username,omitempty"`
	Description         string `json:"description,omitempty"`
	InsecureSkipHostKey bool   `json:"insecure_skip_host_key,omitempty"`
}

type RepoSpec struct {
	// Credential names a saved credential (Settings → Credentials). When set it
	// replaces the repository's own inline credentials.
	Credential string `json:"credential,omitempty"`
	URL        string `json:"url"`
	Type       string `json:"type"` // https | ssh | none
	Username   string `json:"username,omitempty"`
	// Insecure skips SSH host key verification when no known_hosts is configured.
	InsecureSkipHostKey bool   `json:"insecure_skip_host_key,omitempty"`
	Description         string `json:"description,omitempty"`
}

type RepoStatus struct {
	Connected   bool   `json:"connected"`
	Message     string `json:"message,omitempty"`
	LastChecked string `json:"last_checked,omitempty"`
	HeadRev     string `json:"head_revision,omitempty"`
}

type SourceSpec struct {
	Type        string   `json:"type"` // yaml | kustomize | helm
	Recurse     bool     `json:"recurse,omitempty"`
	ReleaseName string   `json:"release_name,omitempty"`
	ValueFiles  []string `json:"value_files,omitempty"`
	Values      string   `json:"values,omitempty"`
}

type SyncPolicy struct {
	Automated       bool `json:"automated"`
	Prune           bool `json:"prune"`
	SelfHeal        bool `json:"self_heal"`
	IntervalSeconds int  `json:"interval_seconds,omitempty"`
}

type SyncIdentity struct {
	Username string   `json:"username,omitempty"`
	Groups   []string `json:"groups,omitempty"`
}

type AppSpec struct {
	Description        string       `json:"description,omitempty"`
	Repo               string       `json:"repo"`
	Revision           string       `json:"revision"`
	Path               string       `json:"path"`
	Source             SourceSpec   `json:"source"`
	Cluster            string       `json:"cluster"` // cluster CR name
	Namespace          string       `json:"namespace"`
	CreateNamespace    bool         `json:"create_namespace,omitempty"`
	Sync               SyncPolicy   `json:"sync"`
	SyncIdentity       SyncIdentity `json:"sync_identity,omitempty"`
	AllowClusterScoped bool         `json:"allow_cluster_scoped,omitempty"`
	AllowedNamespaces  []string     `json:"allowed_namespaces,omitempty"`
}

type ResourceStatus struct {
	Group     string `json:"group"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Sync      string `json:"sync"`   // Synced | OutOfSync | Missing
	Health    string `json:"health"` // Healthy | Progressing | Degraded | Missing | Unknown
	Message   string `json:"message,omitempty"`
}

type SyncHistory struct {
	Revision string `json:"revision"`
	At       string `json:"at"`
	Trigger  string `json:"trigger"` // auto | manual | rollback
	Actor    string `json:"actor"`
	Result   string `json:"result"` // Succeeded | Failed
	Message  string `json:"message,omitempty"`
}

type AppStatus struct {
	Sync           string           `json:"sync"`                      // Synced | OutOfSync | Unknown | Error
	Health         string           `json:"health"`                    // Healthy | Progressing | Degraded | Missing | Unknown
	Revision       string           `json:"revision,omitempty"`        // latest revision seen in git
	SyncedRevision string           `json:"synced_revision,omitempty"` // last successfully applied
	LastChecked    string           `json:"last_checked,omitempty"`
	LastSynced     string           `json:"last_synced,omitempty"`
	LastAttemptRev string           `json:"last_attempt_revision,omitempty"`
	LastAttemptAt  string           `json:"last_attempt_at,omitempty"`
	Message        string           `json:"message,omitempty"`
	Resources      []ResourceStatus `json:"resources,omitempty"`
	History        []SyncHistory    `json:"history,omitempty"`
}

type AuditLog struct {
	ID          uuid.UUID  `json:"id"`
	UserID      *uuid.UUID `json:"user_id"`
	UserEmail   string     `json:"user_email"`
	ClusterID   *uuid.UUID `json:"cluster_id"`
	ClusterName string     `json:"cluster_name"`
	Actor       string     `json:"actor"`
	Action      string     `json:"action"`
	Resource    string     `json:"resource"`
	Namespace   string     `json:"namespace"`
	Name        string     `json:"name"`
	DryRun      bool       `json:"dry_run"`
	Allowed     bool       `json:"allowed"`
	DenyReason  string     `json:"deny_reason"`
	CreatedAt   time.Time  `json:"created_at"`
}

type WorkloadSummary struct {
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Ready     string `json:"ready"`
	Status    string `json:"status"`
	Age       string `json:"age"`
}

// RoleSpecNamed is a role spec together with its CR name.
type RoleSpecNamed struct {
	Name string
	RoleSpec
}
