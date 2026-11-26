# Development

## Prerequisites

Go 1.25+, Node 20+, Docker (for PostgreSQL), and a Kubernetes cluster to use as the home cluster. A throwaway cluster (k3s, kind) is ideal.

## Run it locally

```bash
make db        # PostgreSQL on the host network (docker-compose.dev.yml)
make api       # API on :8080 — your current kubeconfig context is the home cluster
make ui        # UI on :5173, /api proxied to :8080
```

Open <http://localhost:5173> and bootstrap an administrator. `make api` installs the `k8seditor.io` CRDs in the home cluster the first time — use a cluster you are happy to add them to.

Build and run the containers instead with `make build` and `make up` (needs a `.env`; see [Getting Started](Getting-Started)).

## Tests

```bash
make test                                       # Go unit tests — fake Kubernetes clients, no cluster needed
cd frontend && npm run build                    # type-checks and builds the UI
make e2e KUBECONFIG_E2E=/path/to/disposable     # GitOps end-to-end against a REAL cluster
```

> **The end-to-end suite installs CRDs and creates namespaces.** Run it only against a disposable cluster. A quick one: `docker run -d --privileged -p 6443:6443 rancher/k3s server`.

`GITOPS_ALLOW_LOCAL_REPOS=true` (tests only) lets repository URLs be local paths.

## Repository layout

```
backend/
  cmd/server/            entry point (also `healthcheck`)
  internal/
    api/                 HTTP handlers and routes (api.go)
    auth/                users, roles, permissions, tokens, OIDC
    audit/               PostgreSQL audit log
    config/              environment settings and production checks
    gitops/              reconciler: git, render, compare, apply, health, webhooks
    k8s/                 cluster clients, apply helpers, stored-credential clusters
    kstore/              the k8seditor.io custom-resource store (informer-backed)
    models/              shared types
    policy/              safety policy engine
  migrations/            SQL for the audit log
frontend/src/
  pages/ components/     UI
  lib/                   helpers and static data (e.g. kodemillApps.ts)
db/                      PostgreSQL Dockerfile
deploy/                  rbac.yaml, make-kubeconfig.sh
docs/                    this documentation
.github/workflows/       release pipeline
```

## Conventions

- **State lives in Kubernetes resources**, behind `kstore`. Add a field to the spec type in `models`, not a new database table. PostgreSQL is for the audit log only.
- **Permissions** are a static catalog in `auth/permissions.go`. A new feature adds a permission there, a route guarded by `RequirePermission` in `api/api.go`, and a row in [Users, Roles and SSO](Users-Roles-and-SSO).
- **Anything that changes a cluster** goes through the safety policy and writes an audit entry.
- **Secrets never leave the API**: store them in Secrets, return only "has value" flags, and keep them out of error messages.
- **Streams** (`logs`, `events`) use `fetch` + a stream reader in the UI — `EventSource` cannot send the `Authorization` header.
- **Internal names**: the product is *Simple K8S*; identifiers such as the `k8seditor.io` group keep the old name for compatibility (see [Architecture → Naming](Architecture#naming)). Do not rename them without a migration.
- **UI**: use the shared pieces — `Toast` for success/error popups, `useConfirm()` for confirmations (never `window.confirm`), `IconButton` for icon actions, `Combobox` for searchable selects.

## Documentation

The `docs/` folder is the documentation; edit pages there. If a GitHub wiki is available for the repository (wikis on private repositories need a paid plan), `scripts/publish-wiki.sh` publishes them to it. Page names use dashes (`Cluster-Access.md` → *Cluster Access*), and `_Sidebar.md` is the wiki navigation.
