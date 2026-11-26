# Configuration

You normally only edit **`.env`** (see `.env.example` in the repository root); Compose passes the right values to each container. This section shows exactly what each service receives, so nothing is a surprise.

## `api` (Go backend)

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

## `web` (nginx + UI)

| Variable | Required | Default | Purpose |
|---|---|---|---|
| `API_UPSTREAM` | no | `api:8080` | `host:port` that `/api` is proxied to. Change it only if your API service has another name or runs elsewhere. |

The container listens on **8080**; Compose publishes it on the host as `WEB_PORT` (default `8080`). It needs nothing else.

## `db` (PostgreSQL)

| Variable | Required | Default in Compose | Purpose |
|---|---|---|---|
| `POSTGRES_PASSWORD` | **yes** | — (from `.env`) | Password of the database user. Must match what the API uses — Compose wires both from the same `.env` value. |
| `POSTGRES_USER` | no | `k8seditor` | Database user (fixed in Compose). |
| `POSTGRES_DB` | no | `k8seditor` | Database name (fixed in Compose). |

The `db` volume (`dbdata`) holds the audit log; the API creates and migrates its tables itself.

## Settings only Compose reads

| Variable | Required | Default | Purpose |
|---|---|---|---|
| `KUBECONFIG_FILE` | **yes** | — | Host path of the kubeconfig mounted into `api`. |
| `PUBLIC_URL` | recommended | `http://localhost:8080` | Feeds `CORS_ORIGIN`. |
| `WEB_PORT` | no | `8080` | Host port for `web` (use `127.0.0.1:8080` to bind to localhost behind a proxy). |
| `REGISTRY`, `TAG` | no | `ghcr.io/kodemillhq`, `latest` | Image names/tag for `docker compose build/push/pull`. |

> **Quick check:** with the three required values set — `POSTGRES_PASSWORD`, `JWT_SECRET`, `KUBECONFIG_FILE` — the stack starts. Everything else has a safe default.

## Related

- [Getting Started](Getting-Started) — the three values you must set
- [Operations](Operations) — TLS, backups, upgrades
- [Users, Roles and SSO](Users-Roles-and-SSO#single-sign-on-oidc) — the `OIDC_*` settings in context
