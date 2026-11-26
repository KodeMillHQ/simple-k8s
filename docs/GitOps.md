# GitOps

Applications keep a namespace in a cluster in line with a path in a Git repository — the model popularised by Argo CD, built into Simple K8S.

## Concepts

| Concept | What it is |
|---|---|
| **Credential** | A saved SSH key or username/password/token (**Settings → Credentials**). Write-only; reusable by many repositories. |
| **Repository** | A Git URL plus how to authenticate (**Settings → Repositories** or **GitOps → Repositories**). |
| **Application** | Repository + revision + path + manifest type → destination cluster and namespace, with a sync policy and a sync identity. |

## 1. Credentials

**Settings → Credentials → Add credential**

- **SSH key** — private key (and passphrase if it has one), plus a `known_hosts` entry (`ssh-keyscan -t ed25519 github.com`). A key that does not parse is rejected immediately. Host-key verification can be skipped only by ticking an explicit, clearly marked box.
- **Username & password / token** — for HTTPS. The username is optional for access tokens.

A credential that a repository uses cannot be deleted. Needs `repos:manage`.

## 2. Repositories

**Connect repository**: URL, then authentication — *None* (public), a **saved credential**, or one entered inline. After saving, **Test** shows the branches and tags reachable with the credential; the status column shows the last check.

- URLs must be `https://`, `ssh://` or `git@host:path` — local paths and `file://` are refused.
- Each repository has a **webhook secret**, shown once on creation (rotate it by editing the repository).

### Webhooks

Point your Git host at `https://<your-site>/api/v1/webhooks/<repository-name>`, content type JSON, with the repository's webhook secret. GitHub/Gitea (HMAC-SHA256) and GitLab (secret token) are supported. A verified push refreshes every application using that repository immediately; without webhooks the reconciler polls.

## 3. Applications

**GitOps → Applications → New application**

| Field | Meaning |
|---|---|
| Repository, revision | A branch, tag or commit; empty means the default branch. |
| Path | Directory in the repository that holds the manifests. Must stay inside the repository. |
| Manifest type | **Plain YAML** (optionally including subdirectories), **Kustomize**, or **Helm** (release name, values files relative to the chart, inline values). |
| Destination | A registered cluster and a namespace; optionally *create the namespace if missing*. |
| Sync policy | **Automated** (apply new commits), **Prune** (delete what left Git), **Self-heal** (revert manual changes), poll interval ≥ 30 s (default 180 s). |
| Sync identity | The Kubernetes user/groups the application is applied as. |
| Allow cluster-scoped / extra namespaces | Administrator-only limits widening — see below. |

Helm charts are rendered locally (`helm template` semantics); chart dependencies must be vendored into the chart's `charts/` directory. Kustomize remote bases and `helmCharts` inflation are not supported — vendor them.

### Sync identity

An application is applied by **impersonating** the Kubernetes user/groups you set, so the cluster's own RBAC bounds what Git can change. People without `clusters:manage` can only deploy as **their own mapped identity** on that cluster ([Who can act](Cluster-Access#who-can-act)), within their allowed namespaces; leaving the identity empty defaults to it. Only administrators may leave it empty to use the API's own credentials, or choose another identity.

## 4. Working with an application

The application page shows:

- **Status** — *Sync* (Synced / Out of sync / Error) and *Health* (Healthy / Progressing / Degraded / Missing), the last revision, and the mode.
- **Resources** — the live tree: each object's sync state and health, with ReplicaSets and Pods nested under their owners. **Click any resource** for its live manifest (secret values redacted), events and drift diff, and a shortcut to a pod's logs.
- **Diff** — what differs between Git and the cluster, per object.
- **Events** — live Kubernetes events for the application's objects.
- **Logs** — live logs per pod and container, with *follow*, *previous container* and line count.
- **History** — the last 10 syncs: revision, trigger (auto, manual, rollback), who, result.
- **Settings** — edit the application.

Buttons: **Refresh** (re-compare now), **Sync** (apply now), **Delete**.

### Rollback

On **History**, *Roll back to this* syncs a past successful revision and **turns automated sync off**, so Git's newer commits are not re-applied until you re-enable it. Rollback is limited to revisions in the application's successful history.

### Deleting

Deleting an application leaves its deployed resources in the cluster, unmanaged. Tick *also delete the resources it deployed* and type the application's name to remove them too.

## Safety model

- **Destination limits.** A manifest may only touch the destination namespace plus an administrator-approved list. Cluster-scoped objects (CRDs, ClusterRoles, …) need an explicit allowance. The editor's own namespace and `k8seditor.io` resources can never be managed by an application.
- **Prune only deletes what it owns.** Pruning is inventory-based: only objects from the application's last sync that still carry **both** its tracking label (`k8s-editor.io/app`) and uid annotation (`k8s-editor.io/app-uid`) are ever deleted. Pruning cluster-scoped objects needs the same allowance as creating them.
- **Manual sync and rollback are checked as the person.** The safety policy is evaluated for every change as the person who pressed the button; `require_confirm` rules ask for confirmation. Automatic syncs run as the sync identity.
- **Drift detection uses a server-side-apply dry run**, so fields owned by other controllers (an HPA's replica count, for instance) are not reported as drift.
- **Everything is audited** as `gitops:<application>` plus the triggering person.
- **Sources are constrained**: no local repository paths, symlinks are not checked out, paths cannot escape the repository, and Kustomize/Helm cannot fetch remote content.

## Troubleshooting

See [Troubleshooting](Troubleshooting#gitops).
