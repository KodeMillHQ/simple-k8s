# Users, Roles and SSO

All of this lives under **Admin → Access** (permission `users:manage`) and is stored as Kubernetes resources — see [Architecture](Architecture#where-data-lives).

## People

**Access → People** lists everyone who can sign in. Select a person to:

- change their **display name**, **roles** and **groups**,
- grant **per-application access** (below),
- **reset their password**, **disable** or **delete** the account.

New people are invited with an email, display name, initial password and one or more roles. People who sign in through SSO are created on their first login.

## Roles and permissions

A **role** is a named list of permissions. Three built-in roles are always present:

| Role | Intended for | Permissions |
|---|---|---|
| `viewer` | read-only access | `clusters:read`, `workloads:read`, `nodes:read`, `rbac:read`, `repos:read`, `apps:read` |
| `operator` | day-to-day changes | viewer's, plus `workloads:write`, `workloads:delete`, `exec:pod`, `apps:sync` |
| `platform-admin` | administrators | everything (`*`); cannot be edited |

Built-in roles cannot be deleted. Create your own under **Access → Roles**: pick permissions from the catalog, optionally map **SSO groups** (below). A role can hold wildcards: `*` (everything) or `apps:*` (every `apps:` permission).

### Permission catalog

| Permission | Allows | Area |
|---|---|---|
| `clusters:read` | View registered clusters | clusters |
| `clusters:manage` | Register and configure clusters | clusters |
| `workloads:read` | View workloads and resources | workloads |
| `workloads:write` | Create and update workloads | workloads |
| `workloads:delete` | Delete workloads (subject to safety policy) | workloads |
| `exec:pod` | Execute commands in pods | workloads |
| `nodes:read` | View cluster nodes | infrastructure |
| `nodes:cordon` | Cordon and uncordon nodes | infrastructure |
| `rbac:read` | View K8s RBAC | security |
| `rbac:manage` | Manage K8s RBAC | security |
| `repos:read` | View connected Git repositories | gitops |
| `repos:manage` | Connect, edit and remove Git repositories | gitops |
| `apps:read` | View applications, events and logs | gitops |
| `apps:sync` | Sync and refresh applications | gitops |
| `apps:manage` | Create, edit, delete applications; rollback | gitops |
| `users:read` | View dashboard users | admin |
| `users:manage` | Manage dashboard users, roles and tokens | admin |
| `audit:read` | View audit logs | admin |
| `policies:manage` | Manage safety policies | admin |
| `changes:approve` | Approve or reject changes other people ask for | admin |

### Escalation guards

- You can only grant permissions you **hold yourself**, when assigning roles, creating roles and creating API tokens.
- You cannot modify, reset the password of, or delete a person who holds permissions you do not.
- The last person able to manage users cannot be removed, disabled or demoted, and nobody can disable or delete their own account.

## Per-application access

On a person's page, **Per-application access** grants a role's `apps:*` permissions on **one application** (or `All applications`) without giving them the role globally. For example, give a developer `operator` on the `shop` app only: they can see, sync and read logs of `shop`, and nothing else. Within an application, *manage* implies *sync* implies *read*.

## API tokens

**Access → API tokens** creates tokens for scripts and CI (`Authorization: Bearer k8se_…`). A token has a name, one or more roles, and an optional expiry. The token is shown **once**. Tokens:

- carry only the roles you choose, and never more than their creator holds,
- stop working when their owner is disabled or deleted,
- cannot create other tokens.

## Single sign-on (OIDC)

Set these on the `api` ([Configuration](Configuration)):

```
OIDC_ISSUER=https://login.example.com
OIDC_CLIENT_ID=...
OIDC_CLIENT_SECRET=...
OIDC_REDIRECT_URL=https://simple-k8s.example.com/api/v1/auth/oidc/callback
OIDC_DEFAULT_ROLE=viewer
OIDC_GROUPS_CLAIM=groups
```

At your identity provider: register that redirect URI, request the scopes `openid email profile`, and make sure the `email` claim is present. The login page then shows **Sign in with SSO**.

- A person is matched by email. New people get `OIDC_DEFAULT_ROLE`; existing accounts with the same email are linked.
- **Group mapping:** on a role, list the SSO group names whose members should receive it. Group membership is read from the ID token (`OIDC_GROUPS_CLAIM`) and **refreshed at every login**, so removing someone from a group in your identity provider removes the role at their next sign-in.
- Sessions last 12 hours.
