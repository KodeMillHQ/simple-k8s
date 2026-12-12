# Security

## Model in one page

- **Kubernetes RBAC is the final authority.** People act on clusters by impersonation, so what they can do is bounded by the Kubernetes identity their role maps to — dashboard roles can only restrict further, never grant more.
- **Secrets are write-only.** Password hashes, repository credentials, webhook secrets and cluster credentials are stored in Kubernetes Secrets and never returned by the API. Secret *values* of workloads are never shown in the UI (manifests redact them).
- **Everything privileged is audited** to PostgreSQL.
- **The API is least-privilege by default**: the generated service account can manage only its own resources and impersonate.

## Hardening checklist

- [ ] TLS in front of `web` ([Operations](Operations#putting-it-online)).
- [ ] Strong, unique `JWT_SECRET` and `POSTGRES_PASSWORD`; `.env` never committed.
- [ ] The first administrator created right after the first start.
- [ ] Every role mapped to a **least-privilege** Kubernetes identity under **Who can act**; avoid `--cluster-admin` for the API's service account.
- [ ] Safety policies reviewed — `junior-guardrails` is a starting point, not a ceiling.
- [ ] SSO enabled for staff; `OIDC_DEFAULT_ROLE=viewer`.
- [ ] Application sync identities are scoped service accounts/groups, not cluster-admin.
- [ ] API tokens short-lived and limited to the roles they need.
- [ ] Database not published; backups encrypted ([Operations](Operations#backups)).
- [ ] Containers left as shipped: non-root, read-only filesystem, no extra capabilities.

## What is protected, and how

| Concern | Protection |
|---|---|
| Privilege escalation through user management | You can only grant permissions you hold; you cannot modify people who hold more than you; the last user-manager is protected. |
| Privilege escalation through applications | Non-admins can only deploy as their own mapped identity, within their allowed namespaces; widening limits is admin-only. |
| Malicious kubeconfig uploaded to add a cluster | No exec/auth-provider plugins, no file paths, no proxy, `https` only, TLS verification on unless explicitly waived. |
| Reading local files or SSRF through repositories | Only `https`/`ssh` URLs; symlinks are not checked out; paths cannot leave the checkout; Kustomize/Helm cannot fetch remote content. |
| Forged webhooks | HMAC-SHA256 / secret-token verification; repositories without a secret reject everything. |
| Deleting things Git does not own | Prune is inventory-based and requires both the tracking label and the uid annotation. |
| Stale or reused confirmations | Single-use, 5-minute, bound to person and cluster, and to the exact change. |
| Tokens outliving their owner | API tokens stop working when the owner is disabled or deleted. |
| Weak production secrets | The API refuses to start with a default or short `JWT_SECRET`. |

## Things to be aware of

- The browser keeps the session token in local storage. Use a strict TLS setup and consider short sessions' trade-offs (sessions last 12 hours).
- People with **no role mapping** on a cluster act through the API's own credentials there ([Cluster Access](Cluster-Access#who-acts-when-nobody-is-mapped)). Keep that identity narrow.
- The UI is self-contained: the fonts and the code editor are bundled, so the browser makes no requests to third-party hosts and the dashboard works in air-gapped networks.

## Reporting a vulnerability

Please do not open a public issue. Report it privately via KodeMill's security contact: <https://kodemill.com/.well-known/security.txt>, or <https://kodemill.com/contact/>.
