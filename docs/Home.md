# Simple K8S

**Simple K8S** is a safe Kubernetes operations dashboard with GitOps, built by [KodeMill](https://kodemill.com).

It sits between your team and your clusters:

- **People get dashboard roles** (viewer, operator, admin, or your own) that are enforced *on top of* Kubernetes RBAC.
- **Risky changes are guarded**: safety policies block or demand confirmation, namespace allow-lists keep juniors in their lane, and everything is audited.
- **Git drives deployments**: connect a repository, create an application, and the cluster is kept in line with it — with live health, diffs, events, logs and one-click rollback.
- **Several clusters, one place**: add as many clusters as you need and switch between them from the top bar.

## Where to start

| I want to… | Read |
|---|---|
| Install it and sign in for the first time | [Getting Started](Getting-Started) |
| Know every setting each container needs | [Configuration](Configuration) |
| Understand how the pieces fit | [Architecture](Architecture) |
| Connect clusters and map people to Kubernetes identities | [Cluster Access](Cluster-Access) |
| Manage users, roles, SSO and API tokens | [Users, Roles and SSO](Users-Roles-and-SSO) |
| Understand guardrails and confirmations | [Safety and Guardrails](Safety-and-Guardrails) |
| Apply or edit YAML | [Applying YAML](Applying-YAML) |
| Deploy from Git | [GitOps](GitOps) |
| Run it in production, back it up, upgrade it | [Operations](Operations) |
| Fix a problem | [Troubleshooting](Troubleshooting) |
| Harden an install | [Security](Security) |
| Call the API | [API Reference](API-Reference) |
| Build, test or contribute | [Development](Development) |
| Cut a release | [Releasing](Releasing) |

## At a glance

```
 browser ──► web (nginx: UI + /api proxy) ──► api (Go) ──► db (PostgreSQL: audit log)
                                                │
                                                └──► home cluster   (users, roles, repos, apps stored as k8seditor.io resources)
                                                └──► other clusters (deployment targets, reached by impersonation)
```

> Simple K8S was previously called *K8s Editor*. Some internal identifiers keep the original name so existing installs and their data keep working — see [Architecture → Naming](Architecture#naming).

*License: Apache-2.0, © KodeMill — see the repository's `LICENSE` and `NOTICE` files.*
