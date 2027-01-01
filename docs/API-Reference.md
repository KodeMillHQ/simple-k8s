# API Reference

The API is JSON over HTTP, served under `/api/v1` (the `web` container proxies it, so the browser uses the same origin).

## Authentication

- **Sessions:** `POST /api/v1/auth/login` with `{"email","password"}` returns a JWT valid for 12 hours. Send it as `Authorization: Bearer <jwt>`.
- **API tokens:** create them under **Admin → Access → API tokens** and send `Authorization: Bearer k8se_…`. See [Users, Roles and SSO](Users-Roles-and-SSO#api-tokens).
- **First administrator:** `POST /api/v1/auth/bootstrap` works only while no user exists.
- **SSO:** `GET /api/v1/auth/oidc/config|login|callback`.
- **Webhooks** are the one exception: they are authenticated by a signature, not a bearer token.

## Permissions

The *Permission* column is the dashboard permission a route requires (see the [catalog](Users-Roles-and-SSO#permission-catalog)). `login` means any signed-in user: the handler then checks permissions itself — application routes accept either the global `apps:*` permission or a per-application grant, and non-matching applications answer `404`.

Errors are JSON: `{"error": "message"}` with a suitable HTTP status. `403` means a missing permission or a safety-policy denial; `409` means a conflict (for example deleting something still in use).

## Health

| Method | Path | Permission |
|---|---|---|
| GET | `/healthz` | `none` |

## Webhooks

| Method | Path | Permission |
|---|---|---|
| POST | `/api/v1/webhooks/{repoName}` | `none` |

## Session

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/me` | `login` |
| GET | `/api/v1/about` | `login` |

## Clusters

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/clusters` | `clusters:read` |
| POST | `/api/v1/clusters` | `clusters:manage` |
| POST | `/api/v1/clusters/connect/inspect` | `clusters:manage` |
| POST | `/api/v1/clusters/connect` | `clusters:manage` |
| PUT | `/api/v1/clusters/{clusterID}/credentials` | `clusters:manage` |
| PUT | `/api/v1/clusters/{clusterID}` | `clusters:manage` |
| DELETE | `/api/v1/clusters/{clusterID}` | `clusters:manage` |
| GET | `/api/v1/clusters/{clusterID}/health` | `clusters:read` |
| GET | `/api/v1/clusters/{clusterID}/namespaces` | `workloads:read` |
| GET | `/api/v1/clusters/{clusterID}/workloads/{kind}/{namespace}/{name}` | `workloads:read` |
| GET | `/api/v1/clusters/{clusterID}/workloads` | `workloads:read` |
| GET | `/api/v1/clusters/{clusterID}/attention` | `workloads:read` |
| GET | `/api/v1/clusters/{clusterID}/workloads/{kind}/{namespace}/{name}/revisions` | `workloads:write` |
| GET | `/api/v1/clusters/{clusterID}/pods` | `workloads:read` |
| GET | `/api/v1/clusters/{clusterID}/pods/{namespace}/{name}/logs` | `workloads:read` |
| POST | `/api/v1/clusters/{clusterID}/pods/{namespace}/{name}/exec` | `exec:pod` |
| POST | `/api/v1/clusters/{clusterID}/pods/{namespace}/{name}/portforward` | `workloads:write` |
| DELETE | `/api/v1/clusters/{clusterID}/portforward/{sessionID}` | `workloads:write` |
| GET | `/api/v1/clusters/{clusterID}/pods/{namespace}/{name}` | `workloads:read` |
| GET | `/api/v1/clusters/{clusterID}/scope` | `workloads:read` |
| GET | `/api/v1/clusters/{clusterID}/nodes` | `nodes:read` |
| GET | `/api/v1/clusters/{clusterID}/nodes/{name}` | `nodes:read` |
| POST | `/api/v1/clusters/{clusterID}/actions/evaluate` | `login` |
| POST | `/api/v1/clusters/{clusterID}/actions/execute` | `login` |
| POST | `/api/v1/clusters/{clusterID}/actions/confirm` | `login` |
| POST | `/api/v1/clusters/{clusterID}/apply/preview` | `workloads:write` |
| POST | `/api/v1/clusters/{clusterID}/apply` | `workloads:write` |
| GET | `/api/v1/clusters/{clusterID}/manifest` | `workloads:write` |
| GET | `/api/v1/clusters/{clusterID}/api-resources` | `workloads:write` |
| GET | `/api/v1/clusters/{clusterID}/resources` | `workloads:write` |
| GET | `/api/v1/clusters/{clusterID}/bindings` | `clusters:manage` |
| POST | `/api/v1/clusters/{clusterID}/bindings` | `clusters:manage` |
| POST | `/api/v1/clusters/{clusterID}/changes` | `workloads:write` |

### Actions

`evaluate` checks an action and describes its effect, `execute` runs it, and `confirm` runs it with the token `evaluate` returned. The body names one object and exactly one operation:

```json
{ "verb": "update", "resource": "deployments", "namespace": "shop", "name": "web", "replicas": 3 }
```

| Operation | `verb` | Field | Resources | Permission |
|---|---|---|---|---|
| Delete | `delete` | — | workloads, pods | `workloads:delete` |
| Restart | `update` | `"restart": true` | deployments, statefulsets, daemonsets | `workloads:write` |
| Scale | `update` | `"replicas": n` | deployments, statefulsets | `workloads:write` |
| Roll back | `update` | `"revision": n` | deployments, statefulsets, daemonsets | `workloads:write` |
| Cordon / uncordon | `update` | `"unschedulable": true` / `false` | nodes (no namespace) | `nodes:cordon` |

Any other combination answers `400`. `evaluate` returns `impact`, a list of `{"level": "info|warning|danger", "text"}`.

## Change requests

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/changes` | `login` |
| GET | `/api/v1/changes/{changeID}` | `login` |
| POST | `/api/v1/changes/{changeID}/cancel` | `login` |
| GET | `/api/v1/changes/{changeID}/preview` | `changes:approve` |
| POST | `/api/v1/changes/{changeID}/approve` | `login` |
| POST | `/api/v1/changes/{changeID}/reject` | `login` |

People see their own requests; `changes:approve` sees all of them. `approve` and `reject` check `changes:approve` in the handler, so a refused attempt is audited. `approve` needs the `digest` of the request that was reviewed.

## Cluster access settings

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/settings/cluster-access` | `clusters:read` |
| PUT | `/api/v1/settings/kubeconfig-path` | `clusters:manage` |
| POST | `/api/v1/settings/kubeconfig/reload` | `clusters:manage` |
| POST | `/api/v1/settings/contexts/register` | `clusters:manage` |
| POST | `/api/v1/settings/contexts/test` | `clusters:read` |
| GET | `/api/v1/kubecontexts` | `login` |

## Role → identity mappings

| Method | Path | Permission |
|---|---|---|
| PUT | `/api/v1/bindings/{bindingID}` | `clusters:manage` |
| DELETE | `/api/v1/bindings/{bindingID}` | `clusters:manage` |

## Roles

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/admin/dashboard-roles` | `clusters:manage` |
| GET | `/api/v1/admin/roles` | `users:manage` |
| POST | `/api/v1/admin/roles` | `users:manage` |
| PUT | `/api/v1/admin/roles/{roleID}` | `users:manage` |
| DELETE | `/api/v1/admin/roles/{roleID}` | `users:manage` |
| GET | `/api/v1/admin/permissions` | `users:manage` |

## API tokens

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/admin/tokens` | `users:manage` |
| POST | `/api/v1/admin/tokens` | `users:manage` |
| DELETE | `/api/v1/admin/tokens/{tokenID}` | `users:manage` |

## Audit

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/audit` | `audit:read` |

## Users

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/admin/users` | `users:manage` |
| POST | `/api/v1/admin/users` | `users:manage` |
| PUT | `/api/v1/admin/users/{userID}` | `users:manage` |
| DELETE | `/api/v1/admin/users/{userID}` | `users:manage` |

## Safety policies

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/admin/safety-policies` | `policies:manage` |
| GET | `/api/v1/admin/safety-policies/{policyID}` | `policies:manage` |
| POST | `/api/v1/admin/safety-policies` | `policies:manage` |
| PUT | `/api/v1/admin/safety-policies/{policyID}` | `policies:manage` |
| DELETE | `/api/v1/admin/safety-policies/{policyID}` | `policies:manage` |
| GET | `/api/v1/admin/advice-rules` | `policies:manage` |

## Repositories

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/repos` | `repos:read` |
| POST | `/api/v1/repos` | `repos:manage` |
| PUT | `/api/v1/repos/{repoID}` | `repos:manage` |
| DELETE | `/api/v1/repos/{repoID}` | `repos:manage` |
| POST | `/api/v1/repos/{repoID}/test` | `repos:manage` |

## Saved credentials

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/credentials` | `repos:read` |
| POST | `/api/v1/credentials` | `repos:manage` |
| PUT | `/api/v1/credentials/{credID}` | `repos:manage` |
| DELETE | `/api/v1/credentials/{credID}` | `repos:manage` |

## Applications

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/apps` | `login` |
| POST | `/api/v1/apps` | `apps:manage` |
| GET | `/api/v1/apps/{appName}` | `login` |
| PUT | `/api/v1/apps/{appName}` | `login` |
| DELETE | `/api/v1/apps/{appName}` | `login` |
| POST | `/api/v1/apps/{appName}/sync` | `login` |
| POST | `/api/v1/apps/{appName}/rollback` | `login` |
| POST | `/api/v1/apps/{appName}/refresh` | `login` |
| GET | `/api/v1/apps/{appName}/diff` | `login` |
| GET | `/api/v1/apps/{appName}/tree` | `login` |
| GET | `/api/v1/apps/{appName}/resource` | `login` |
| GET | `/api/v1/apps/{appName}/pods` | `login` |
| GET | `/api/v1/apps/{appName}/events` | `login` |
| GET | `/api/v1/apps/{appName}/events/stream` | `login` |
| GET | `/api/v1/apps/{appName}/logs` | `login` |

## Streaming endpoints

- `GET /api/v1/apps/{name}/events/stream` — newline-delimited JSON, one `{"type","event"}` object per line; blank lines are keep-alives.
- `GET /api/v1/apps/{name}/logs?pod=&container=&namespace=&follow=true&tail=300&previous=false` — plain text, one log line per line. The pod must belong to the application.

Both stay open until the client disconnects. Use `fetch` with a stream reader rather than `EventSource` (which cannot send the `Authorization` header), and do not put tokens in URLs.

## Webhooks

`POST /api/v1/webhooks/{repository}` triggers an immediate refresh of every application using that repository. It verifies **one** of: GitHub/Gitea `X-Hub-Signature-256` / `X-Gitea-Signature` (HMAC-SHA256 of the body with the repository's webhook secret) or GitLab `X-Gitlab-Token`. Invalid or missing signatures answer `401` with no hint about which repositories exist. The secret is shown once when the repository is created (or when you rotate it).

## Health

`GET /healthz` returns `{"status":"ok"}` without authentication; both the API and web containers use it for health checks.
