# Architecture

## Components

```
 browser ──► web ──► api ──► db
                      │
                      ├──► home cluster   (control-plane state as k8seditor.io resources + Secrets)
                      └──► target clusters (read/write on behalf of users, via impersonation)
```

| Container | Technology | Responsibility |
|---|---|---|
| `web` | nginx (unprivileged) | Serves the React UI, proxies `/api` to the API. Streams (logs, events) are not buffered. The only published container. |
| `api` | Go | Authentication, permission checks, safety policy, audit, the GitOps reconciler, and all cluster access. |
| `db` | PostgreSQL 16 | The **audit log** — nothing else. |

## Where data lives

| Data | Stored in | Notes |
|---|---|---|
| Users, roles, API tokens | `EditorUser`, `EditorRole`, `EditorToken` resources (home cluster) | API tokens are stored as SHA-256 hashes. |
| Registered clusters, role→identity mappings, safety policies | `EditorCluster`, `ClusterBinding`, `SafetyPolicy` | |
| Changes waiting for approval, and recent decisions | `ChangeRequest` | removed after 30 days |
| Repositories, applications (spec **and** live status), saved credentials | `Repository`, `Application`, `EditorCredential` | Sync history (last 10) is part of the application's status. |
| Password hashes, repository credentials, webhook secrets, credentials of UI-added clusters | **Secrets** in the editor namespace (`k8s-editor` by default) | Never returned by the API. |
| Audit log | PostgreSQL `audit_logs` | Append-only; written for every audited action, including each sync. |
| Settings such as the kubeconfig path | ConfigMap `k8s-editor-settings` in the editor namespace | |
| Cloned Git repositories | `/data/git` volume in `api` | A cache; safe to delete. |
| Confirmation tokens, SSO state | memory | Short-lived; lost on restart. |

Because the state is Kubernetes resources, it is backed up with your usual cluster tooling and survives replacing the `api` container.

## The home cluster and target clusters

- The **home cluster** is where Simple K8S keeps its own resources. When the API runs inside a cluster it is that cluster (via the service account); with Docker it is the context in the mounted kubeconfig (`HOME_CONTEXT`).
- **Target clusters** are the clusters people work on. Each is either a *kubeconfig context* on the API host or a cluster added in the UI with *stored credentials*. The home cluster is registered as a target automatically.

## How a request is authorized

1. The browser sends a JWT (or an `k8se_…` API token) with each request.
2. The API checks the **dashboard permission** (e.g. `workloads:write`). Application routes also accept **per-application grants**.
3. For cluster actions it evaluates the **safety policy** for the user's roles: deny, require confirmation, namespace allow-list, no cluster-scoped changes.
4. It maps the user's role to a **Kubernetes identity** (**Who can act**) and calls the cluster **impersonating** that identity, so Kubernetes' own RBAC is the last line of defence.
5. The action is written to the audit log.

## How a GitOps sync works

1. The reconciler (inside the API, single instance) polls each application's repository (≥ 30 s, or immediately on a webhook).
2. It fetches the revision, **renders** the manifests (plain YAML, Kustomize or Helm), and normalises them (destination namespace, tracking label and annotation).
3. It compares each object with the cluster using a **server-side-apply dry run**, so drift detection ignores fields other controllers own.
4. If the policy says so (automated sync, or a person pressed **Sync**), it **authorizes** the changes, applies them as the application's **sync identity**, optionally prunes objects that left Git, and records history and an audit entry.

Details and safety rules: [GitOps](GitOps).

## Single instance

The reconciler's per-application locks and the confirmation tokens live in the API's memory, so run **one** `api` replica. The `web` container is stateless and can be scaled freely.

## Naming

The product was renamed from *K8s Editor* to **Simple K8S**. Everything people see uses the new name. These identifiers keep the original name on purpose, because renaming them would orphan data already stored in clusters:

| Identifier | Value |
|---|---|
| Custom resource group | `k8seditor.io/v1` |
| Tracking label / annotation on managed objects | `k8s-editor.io/app`, `k8s-editor.io/app-uid` |
| Default namespace, service account, Secret names | `k8s-editor` |
| API token prefix | `k8se_` |
| Server-side-apply field manager | `k8s-editor`, `k8s-editor-gitops` |
| Environment variable | `K8S_EDITOR_ENV` |
