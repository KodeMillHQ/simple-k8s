# Simple K8S

A **safe Kubernetes operations dashboard with GitOps**, built by [KodeMill](https://kodemill.com).

It layers **dashboard roles** on top of **Kubernetes RBAC** (impersonation + safety guardrails) so junior engineers can ship changes without one-click cluster disasters, and it adds **ArgoCD-style applications**: connect a Git repository, and the cluster is kept in line with it — with live resource trees, diffs, events, logs and one-click rollback.

![Simple K8S showing an application out of sync with Git, with the diff of what differs (sample data)](docs/images/simple-k8s-drift.png)

*An application that has drifted from Git: the diff shows 2 replicas in Git against 5 in the cluster. Screen shows sample data.*

- **Dashboard roles & guardrails** — viewer / operator / admin out of the box, custom roles, per-app access, confirmation prompts for risky changes, namespace allow-lists.
- **Help when something breaks** — a "needs attention" list, plain-word explanations with the evidence and next steps, and rollback with a diff first.
- **Know before you click** — every action shows what it will stop, manifests are checked for common mistakes, and a blocked change can be sent to a senior for approval.
- **GitOps** — repositories and saved credentials, YAML / Kustomize / Helm sources, auto-sync with prune and self-heal, webhooks, sync history and rollback.
- **Kubernetes-native** — users, roles, repos and apps are stored as custom resources in your cluster. Postgres holds only the audit log.
- **SSO** — optional OpenID Connect, with group → role mapping.

## Quick start

You need Docker (with Compose), `kubectl` pointing at the cluster that will store Simple K8S's state, and `openssl`:

```bash
git clone https://github.com/KodeMillHQ/simple-k8s.git && cd simple-k8s
./deploy/make-kubeconfig.sh                       # least-privilege kubeconfig for the API
cp .env.example .env                              # set POSTGRES_PASSWORD, JWT_SECRET (openssl rand -hex 32), KUBECONFIG_FILE=./deploy/k8s-editor.kubeconfig
docker compose up -d --build
```

Open <http://localhost:8080> → **First install? Bootstrap admin** → create the administrator. Step-by-step, including your first GitOps application: **[Getting Started](docs/Getting-Started.md)**.

## Documentation

Full documentation lives in [`docs/`](docs/Home.md) (it can also be published to a GitHub wiki with `scripts/publish-wiki.sh`):

[Getting Started](docs/Getting-Started.md) · [Configuration](docs/Configuration.md) · [Architecture](docs/Architecture.md) · [Cluster Access](docs/Cluster-Access.md) · [Users, Roles and SSO](docs/Users-Roles-and-SSO.md) · [Safety and Guardrails](docs/Safety-and-Guardrails.md) · [Applying YAML](docs/Applying-YAML.md) · [GitOps](docs/GitOps.md) · [Operations](docs/Operations.md) · [Troubleshooting](docs/Troubleshooting.md) · [Security](docs/Security.md) · [API Reference](docs/API-Reference.md) · [Development](docs/Development.md) · [Releasing](docs/Releasing.md)

## Architecture

```
 browser ──► web (nginx: UI + /api proxy) ──► api (Go) ──► db (PostgreSQL: audit log)
                                                │
                                                └──► Kubernetes API  (home cluster: users, roles, repos, apps as k8seditor.io CRDs)
                                                      └──► other clusters you register (deployment targets, via impersonation)
```

| Container | What it is |
|---|---|
| `web` | React UI served by nginx, which also proxies `/api` to the API (streams for logs/events are not buffered). Only this one is published. |
| `api` | Go API: auth, permission checks, safety policy, audit, GitOps reconciler. **Run a single replica** — the reconciler and confirmation tokens live in memory. |
| `db` | PostgreSQL 16, **audit log only**. The API creates and migrates its own tables. |

## Run it with Docker Compose

### 1. Prerequisites

- Docker with the Compose plugin.
- A Kubernetes cluster to act as the **home cluster** and `kubectl` access to it (to run the helper script once). The home cluster stores users, roles, repositories and applications. Other clusters can be added later as deployment targets.

### 2. Give the API access to a cluster

The API reads a kubeconfig. Don't mount your personal one — its certificate paths won't exist inside the container and it carries your own privileges. Generate a dedicated, self-contained one:

```bash
./deploy/make-kubeconfig.sh                     # uses your current kubectl context
```

This applies [`deploy/rbac.yaml`](deploy/rbac.yaml) (namespace `k8s-editor`, a service account, and only the permissions the API needs: its own CRDs, Secrets in its namespace, and impersonation) and writes `deploy/k8s-editor.kubeconfig` (git-ignored, readable only by you and by the user the API container runs as).

| Situation | Flags |
|---|---|
| Cluster API is reachable from the container at the address in your kubeconfig | none |
| API server is on the Docker host (k3s/kind on the same machine) | `--server https://host.docker.internal:6443 --tls-server-name kubernetes` |
| Specific context | `--context prod` |
| You want dashboard users **without** a role binding to see/change things through the API's own credentials | `--cluster-admin` (grants cluster-admin to the service account — understand the trade-off first) |

Without `--cluster-admin` the API can only act as the identities you map in **Who can act**, which is the safer setup.

### 3. Configure

```bash
cp .env.example .env
openssl rand -hex 32          # → JWT_SECRET
openssl rand -hex 16          # → POSTGRES_PASSWORD
$EDITOR .env                  # set POSTGRES_PASSWORD, JWT_SECRET, KUBECONFIG_FILE, PUBLIC_URL
```

The API refuses to start in production mode with a weak `JWT_SECRET`, and Compose refuses to start without the required values.

### 4. Start

```bash
docker compose up -d --build
docker compose ps             # all three should become "healthy"
```

Open `http://localhost:8080` (or your `WEB_PORT`) → **First install? Bootstrap admin** → create the first administrator (this works only while no user exists). The home cluster is registered automatically as the first deployment target; add more under **Settings → Cluster access** (see below).

On first start the API installs the `k8seditor.io` CRDs and creates its namespace in the home cluster. Set `INSTALL_CRDS=false` if you'd rather install them yourself.

## Environment variables by service

You normally only edit **`.env`** (see [`.env.example`](.env.example)); Compose passes the right values to each container. This section shows exactly what each service receives, so nothing is a surprise.

### `api` (Go backend)

| Variable | Required | Default | Set from `.env` | Purpose |
|---|---|---|---|---|
| `JWT_SECRET` | **yes** | — | `JWT_SECRET` | Signs login sessions. ≥ 32 random characters (`openssl rand -hex 32`); the API refuses to start with a weak one when `K8S_EDITOR_ENV=production`. |
| `DATABASE_URL` | **yes** | `postgres://k8seditor:k8seditor@localhost:5432/k8seditor?sslmode=disable` | built from `POSTGRES_PASSWORD` | PostgreSQL connection string (audit log). Compose points it at the `db` service. |
| `KUBECONFIG` | **yes** | `~/.kube/config` | fixed to `/kube/config` (your `KUBECONFIG_FILE` is mounted there, read-only) | Kubeconfig for the **home cluster**. |
| `CORS_ORIGIN` | recommended | `http://localhost:5173` | `PUBLIC_URL` | The URL users type in the browser. Used for SSO redirects and CORS. |
| `K8S_EDITOR_ENV` | no | `development` (the image sets `production`) | fixed | `production` turns on startup safety checks. |
| `LISTEN_ADDR` | no | `:8080` | — | Address the API listens on inside the container. |
| `HOME_CONTEXT` | no | the kubeconfig's current-context | `HOME_CONTEXT` | Context in `KUBECONFIG` that hosts the `k8seditor.io` resources. |
| `EDITOR_NAMESPACE` | no | `k8s-editor` | `EDITOR_NAMESPACE` | Namespace (in the home cluster) for stored Secrets. |
| `INSTALL_CRDS` | no | `true` | `INSTALL_CRDS` | Install/upgrade the `k8seditor.io` CRDs on start. Set `false` if you install them yourself. |
| `GIT_CACHE_DIR` | no | OS temp dir | fixed to `/data/git` (a volume) | Where cloned repositories are cached. |
| `MIGRATIONS_DIR` | no | `migrations` | fixed to `/migrations` | SQL migrations (baked into the image). |
| `OIDC_ISSUER` | for SSO | — | `OIDC_ISSUER` | Enables single sign-on together with `OIDC_CLIENT_ID`. |
| `OIDC_CLIENT_ID` | for SSO | — | `OIDC_CLIENT_ID` | |
| `OIDC_CLIENT_SECRET` | for SSO | — | `OIDC_CLIENT_SECRET` | |
| `OIDC_REDIRECT_URL` | for SSO | `<CORS_ORIGIN>/api/v1/auth/oidc/callback` | `OIDC_REDIRECT_URL` | Must match what you registered at the identity provider. |
| `OIDC_DEFAULT_ROLE` | no | `viewer` | `OIDC_DEFAULT_ROLE` | Role given to newly provisioned SSO users. |
| `OIDC_GROUPS_CLAIM` | no | `groups` | `OIDC_GROUPS_CLAIM` | ID-token claim that lists group names. |
| `GITOPS_ALLOW_LOCAL_REPOS` | never in production | `false` | — | Testing only: allows repository URLs that are local paths. |

### `web` (nginx + UI)

| Variable | Required | Default | Purpose |
|---|---|---|---|
| `API_UPSTREAM` | no | `api:8080` | `host:port` that `/api` is proxied to. Change it only if your API service has another name or runs elsewhere. |

The container listens on **8080**; Compose publishes it on the host as `WEB_PORT` (default `8080`). It needs nothing else.

### `db` (PostgreSQL)

| Variable | Required | Default in Compose | Purpose |
|---|---|---|---|
| `POSTGRES_PASSWORD` | **yes** | — (from `.env`) | Password of the database user. Must match what the API uses — Compose wires both from the same `.env` value. |
| `POSTGRES_USER` | no | `k8seditor` | Database user (fixed in Compose). |
| `POSTGRES_DB` | no | `k8seditor` | Database name (fixed in Compose). |

The `db` volume (`dbdata`) holds the audit log; the API creates and migrates its tables itself.

### Settings only Compose reads

| Variable | Required | Default | Purpose |
|---|---|---|---|
| `KUBECONFIG_FILE` | **yes** | — | Host path of the kubeconfig mounted into `api`. |
| `PUBLIC_URL` | recommended | `http://localhost:8080` | Feeds `CORS_ORIGIN`. |
| `WEB_PORT` | no | `8080` | Host port for `web` (use `127.0.0.1:8080` to bind to localhost behind a proxy). |
| `REGISTRY`, `TAG` | no | `ghcr.io/kodemillhq`, `latest` | Image names/tag for `docker compose build/push/pull`. |

> **Quick check:** with the three required values set — `POSTGRES_PASSWORD`, `JWT_SECRET`, `KUBECONFIG_FILE` — the stack starts. Everything else has a safe default.

## Putting it online

The stack publishes plain HTTP on one port. Before exposing it, put **TLS** in front of the `web` container.

**Checklist**

1. **TLS reverse proxy** (Caddy, Traefik, nginx, a cloud load balancer, or a Cloudflare Tunnel) → `web:8080`. Forward `X-Forwarded-Proto`. Streams (logs/events) are long-lived: don't set short proxy timeouts or buffering.
2. Set `PUBLIC_URL=https://your-domain` in `.env`.
3. Bind the web port to localhost if the proxy is on the same host: set `WEB_PORT=127.0.0.1:8080` (the value is used as `host:port`).
4. Keep the database private — it is not published and shouldn't be.
5. Use a strong `JWT_SECRET` and `POSTGRES_PASSWORD`, and keep `.env` and the kubeconfig out of git (already in `.gitignore`).
6. Create the admin account **immediately** after the first start: the bootstrap endpoint is open until a user exists.
7. Consider SSO and turning the default role down to `viewer`.

**Caddy example** (automatic HTTPS), on the same host:

```
k8s-editor.example.com {
    reverse_proxy 127.0.0.1:8080 {
        flush_interval -1
    }
}
```

### Pushing the images to a registry

```bash
docker login ghcr.io
echo "REGISTRY=ghcr.io/<your-org>" >> .env && echo "TAG=1.0.0" >> .env
docker compose build
docker compose push           # pushes simple-k8s-web / -api / -db
```

On the server, copy `docker-compose.yml` and `.env`, then `docker compose pull && docker compose up -d`. (`build:` entries are ignored when you only pull.)

### Updating

```bash
git pull
docker compose up -d --build   # or: docker compose pull && docker compose up -d
```

Database migrations run automatically on start, and CRDs are upgraded in place unless `INSTALL_CRDS=false`.

### Backups

| What | Where it lives | How to back it up |
|---|---|---|
| Audit log | `db` volume | `docker compose exec db pg_dump -U k8seditor k8seditor > audit.sql` |
| Users, roles, repos, apps, clusters, bindings, policies | home cluster (`k8seditor.io` resources) | `kubectl get editorusers,editorroles,editortokens,editorclusters,clusterbindings,safetypolicies,editorcredentials,repositories,applications,changerequests -o yaml > state.yaml` |
| Password hashes, repo credentials, webhook secrets | Secrets in `EDITOR_NAMESPACE` | `kubectl -n k8s-editor get secrets -o yaml` — **sensitive**, store encrypted |

Deleting the CRDs deletes everything stored in them.

## Single sign-on (OIDC)

Set in `.env`:

```
OIDC_ISSUER=https://login.example.com
OIDC_CLIENT_ID=...
OIDC_CLIENT_SECRET=...
OIDC_REDIRECT_URL=https://k8s-editor.example.com/api/v1/auth/oidc/callback
```

Provider checklist: register that redirect URI, request scopes `openid email profile`, and make sure the `email` claim is present. New users are created on first login with `OIDC_DEFAULT_ROLE`; existing emails are linked. Roles can be mapped to groups in **Access → Roles**; group membership is refreshed from the ID token at every login.

## Managing several clusters

The cluster dropdown in the top bar switches between clusters; **＋ Add cluster…** (or **Settings → Cluster access → Add cluster**) adds another one. You can:

- **Paste a kubeconfig** (or choose a file). If it holds several contexts you pick one.
- Enter a **server address + bearer token** (+ CA certificate).
- Use **Test connection** before saving — a green popup shows the Kubernetes version; a red one shows why it failed.

Credentials are stored as a Secret in the home cluster and are never shown again; **Update credentials** replaces them and **Remove** deletes them together with the cluster entry. Only inline credentials are accepted: kubeconfigs with exec plugins, file paths, or a proxy are refused, and the server must use `https`. Kubeconfig *contexts* on the API host (the file in `KUBECONFIG`) can still be added from the Contexts table.

Users reach a cluster by impersonation, so the identity you register needs the `impersonate` permission there (see [`deploy/rbac.yaml`](deploy/rbac.yaml)); then map roles under **Who can act**.

## Kubernetes-native state

Everything except the audit log is stored in custom resources in one **home cluster**:

| Resource | Holds |
|---|---|
| `EditorUser`, `EditorRole`, `EditorToken` | People, roles (permission lists, SSO group mappings), API tokens (hashed) |
| `EditorCluster`, `ClusterBinding`, `SafetyPolicy` | Registered clusters, role→impersonation mappings, guardrails |
| `ChangeRequest` | Changes waiting for approval |
| `EditorCredential`, `Repository`, `Application` | Saved repo credentials, Git sources and the apps deployed from them (spec + live status) |

The home cluster is the in-cluster service account when the API runs inside a cluster, otherwise the kubeconfig's `HOME_CONTEXT`. Other registered clusters are only deployment targets.

## GitOps

1. **Settings → Credentials** — save SSH keys (+ `known_hosts`) or username/password/token once (write-only, validated on save).
   **Settings → Repositories** — connect a repo with a saved credential, an inline one, or none (public). *Test* shows branches and tags.
2. **Applications** — pick repo, revision (branch/tag/commit), path, manifest type (plain YAML, Kustomize, Helm with values files/inline values), destination cluster and namespace, and a sync policy: **Automated** applies new commits, **Prune** deletes what left Git, **Self-heal** reverts manual cluster edits. Polling is ≥ 30 s; webhooks refresh immediately.
3. Each app shows a live **resource tree with health**, **diff** (Git vs cluster), **events** (live), **logs** (live, per pod/container), **sync history** and **rollback**. Click any resource for its manifest, events and diff.

Safety model:

- **Sync identity.** Apps are applied by impersonating a Kubernetes user/groups, so cluster RBAC bounds what Git can change. Non-admins can only deploy as their *own* mapped identity, in their allowed namespaces. Only `clusters:manage` users may leave the identity empty (= the API's own credentials).
- **Destination limits.** A manifest may only touch the destination namespace (plus an admin-approved list); cluster-scoped resources need an explicit allowance; the editor's own namespace and `k8seditor.io` resources are never manageable.
- **Prune** only deletes objects from the app's last inventory that still carry *both* its tracking label (`k8s-editor.io/app`) and uid annotation.
- **Manual sync / rollback** evaluate the clicking user's safety policy per change (`require_confirm` → confirmation prompt). Every sync is audited as `gitops:<app>` plus the triggering user.
- **Rollback** syncs a past successful revision and turns automated sync off.
- **Sources.** Repo URLs must be `https`/`ssh` (no local paths); symlinks are not checked out; paths cannot leave the repo; Kustomize remote bases and `helmCharts` are rejected; Helm renders client-side only (vendor chart dependencies).
- **Webhooks.** `POST /api/v1/webhooks/<repo>` (outside JWT auth) verifies GitHub/Gitea HMAC-SHA256 or the GitLab token against the repo's secret; a repo without a secret rejects everything.

## Access management

**Access** (admin) manages people, roles and API tokens:

- Custom **roles** from a permission catalog (`*` and `apps:*`-style wildcards), mappable to **SSO groups**.
- **Per-application grants**: give someone `apps:sync` (or manage) on one app only.
- **API tokens** (`Authorization: Bearer k8se_…`) with roles and an expiry; shown once, and they stop working when their owner is disabled.
- Guards: you can only grant permissions you hold, can't modify users who hold more than you, and the last user able to manage users can't be removed or disabled.

Default roles: **viewer** (read-only), **operator** (create/update/delete in allowed namespaces; risky changes need confirmation), **platform-admin** (everything). The seeded `junior-guardrails` policy denies cluster-scoped deletes of nodes, namespaces, PVs, webhooks and cluster RBAC for viewer/operator and requires confirmation for deletes and workload updates. **Who can act** maps each dashboard role to a Kubernetes identity (impersonated user/groups) per cluster, with an optional namespace allow-list.

## Local development

Prerequisites: Go 1.26+, Node 20+, Docker (for Postgres), and a cluster to use as the home cluster.

```bash
make db        # Postgres on the host network (docker-compose.dev.yml)
make api       # API on :8080 — uses your current kubeconfig context as the home cluster
make ui        # UI on :5173 with /api proxied to :8080
```

```bash
make test                                    # unit tests (fake clients, no cluster)
make e2e KUBECONFIG_E2E=/path/to/disposable  # GitOps end-to-end; installs CRDs — never point at a real cluster
```

`GITOPS_ALLOW_LOCAL_REPOS=true` (testing only) allows repository URLs that are local paths. Build the images locally with `make build`; run the whole stack with `make up` (needs `.env`).

## Project layout

```
backend/    Go API (cmd/server, internal/…), SQL migrations, Dockerfile
frontend/   React + Vite UI, nginx config, Dockerfile
db/         PostgreSQL Dockerfile
deploy/     rbac.yaml, make-kubeconfig.sh
docs/       documentation (publishable to a GitHub wiki with scripts/publish-wiki.sh)
scripts/    publish-wiki.sh
.github/    release pipeline (runs only when a version tag is pushed)
docker-compose.yml       the deployable stack
docker-compose.dev.yml   Postgres only, for local development
```

## API surface (v1)

- `POST /api/v1/auth/bootstrap` (first admin only) · `POST /auth/login` · `GET /auth/oidc/{config,login,callback}`
- `GET/POST /clusters`, `GET /clusters/{id}/{health,namespaces,workloads,pods,nodes}`, `PUT /clusters/{id}` (rename), `DELETE /clusters/{id}`
- `POST /clusters/connect` (+ `/connect/inspect`), `PUT /clusters/{id}/credentials` — add a cluster / rotate its stored credentials
- `POST /clusters/{id}/actions/{evaluate,confirm}` — policy check + confirmation token
- `POST /clusters/{id}/apply/preview`, `POST …/apply`; `GET …/manifest`, `GET …/api-resources`, `GET …/resources`
- `GET/POST /clusters/{id}/bindings`, `PUT/DELETE /bindings/{id}`; `/admin/safety-policies`
- `/admin/users`, `/admin/roles`, `/admin/tokens`, `/admin/permissions`; `GET /audit` (Postgres)
- `/credentials`, `/repos` (+ `POST /repos/{id}/test`), `POST /webhooks/{repo}`
- `/apps`, `GET/PUT/DELETE /apps/{name}`, `POST /apps/{name}/{sync,rollback,refresh}`, `GET /apps/{name}/{diff,tree,resource,pods,events,events/stream,logs}`
- `GET /me`, `GET /about`, `GET /healthz`

## Releases

Pushing a version tag (`git tag v1.0.0 && git push origin v1.0.0`) runs the pipeline: tests → multi-arch images on GHCR → GitHub release with the deployment bundle. Nothing else triggers it. See [Releasing](docs/Releasing.md).

## Roadmap

- Multi-source apps, ApplicationSets, sync waves/hooks
- Scoped API tokens and a richer policy editor
- Multi-cluster overview and capacity planning

## License

Simple K8S is open source under the [Apache License 2.0](LICENSE), © 2026 [KodeMill](https://kodemill.com).

If you redistribute it — as source, a build, or a container image, modified or not — keep the [NOTICE](NOTICE) file with it. It credits KodeMill and links to https://kodemill.com, as section 4(d) of the license requires. The KodeMill name and logos are not licensed for use as your own branding (section 6).
