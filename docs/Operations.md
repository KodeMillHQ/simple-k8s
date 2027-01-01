# Operations

## Putting it online

The Compose stack publishes plain HTTP on one port (`WEB_PORT`). Before exposing it, put **TLS** in front of the `web` container.

1. **TLS reverse proxy** (Caddy, Traefik, nginx, a cloud load balancer or a tunnel) → `web:8080`. Forward `X-Forwarded-Proto`. Logs and events are **long-lived streams**: do not set short proxy timeouts or response buffering.
2. Set `PUBLIC_URL=https://your-domain` in `.env` (used for SSO redirects).
3. Bind the web port to localhost if the proxy runs on the same host: `WEB_PORT=127.0.0.1:8080`.
4. Keep the database private — it is not published and should not be.
5. Create the first administrator **immediately** — the bootstrap endpoint is open until a user exists.
6. Use strong `JWT_SECRET` and `POSTGRES_PASSWORD`; keep `.env` and kubeconfigs out of version control.
7. Consider SSO and make `viewer` the default role.

**Caddy** (automatic HTTPS):

```
simple-k8s.example.com {
    reverse_proxy 127.0.0.1:8080 {
        flush_interval -1
    }
}
```

## Health

| Container | Check |
|---|---|
| `api` | `/k8s-editor healthcheck` (calls `/healthz`) every 15 s |
| `web` | `GET /nginx-health` |
| `db` | `pg_isready` |

`docker compose ps` shows the status. The API starts only after the database is healthy, and `web` after the API.

## Logs

```bash
docker compose logs -f api
```

The API logs each request, GitOps activity and startup information (home cluster, registered clusters, CRD install).

## Upgrading

```bash
git pull
docker compose up -d --build            # or: docker compose pull && docker compose up -d
```

- Database migrations run automatically on start.
- The custom resource definitions are upgraded in place unless `INSTALL_CRDS=false`; in that case apply the new definitions yourself **before** upgrading, or the API will not start. The approvals feature added `changerequests.k8seditor.io`.
- Releases publish versioned images — see [Releasing](Releasing). Pin `TAG` in `.env` to a version for repeatable deployments.

## Backups

| What | Where | How |
|---|---|---|
| Audit log | `db` volume | `docker compose exec db pg_dump -U k8seditor k8seditor > audit.sql` |
| Users, roles, repositories, applications, clusters, mappings, policies | home cluster (`k8seditor.io` resources) | `kubectl get editorusers,editorroles,editortokens,editorclusters,clusterbindings,safetypolicies,editorcredentials,repositories,applications,changerequests -o yaml > state.yaml` |
| Password hashes, repository credentials, webhook secrets, UI-added cluster credentials | Secrets in the editor namespace | `kubectl -n k8s-editor get secrets -o yaml` — **sensitive**, store encrypted |

Restore by re-applying the YAML to the home cluster (and `psql` for the audit log). **Deleting the CRDs deletes everything stored in them.**

## Scaling

Run **one** `api` instance: the reconciler and confirmation tokens are in memory. The `web` container is stateless.

## Rotating secrets

- **`JWT_SECRET`**: change it and restart `api`; everyone signs in again.
- **Database password**: change it in PostgreSQL and `.env`, then restart.
- **Service-account token** (the API's kubeconfig): delete the `k8s-editor-token` Secret in the editor namespace and re-run `deploy/make-kubeconfig.sh`.
- **Repository / cluster credentials**: edit the repository, or use **Update credentials** on the cluster.
- **Webhook secret**: edit the repository and tick *Generate a new webhook secret*; update your Git host.

## Uninstalling

```bash
docker compose down -v                  # removes containers and the database volume
kubectl delete -f deploy/rbac.yaml      # removes the service account and RBAC
kubectl delete crd $(kubectl get crd -o name | grep k8seditor.io)   # DELETES all stored state
```

Resources that applications deployed stay in their clusters.
