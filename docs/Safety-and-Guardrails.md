# Safety and Guardrails

Simple K8S is built so that a mistake is hard to make and easy to undo. Several layers apply, from broad to specific.

## 1. Dashboard permissions

What a person may do at all — see [Users, Roles and SSO](Users-Roles-and-SSO#permission-catalog).

## 2. Role → Kubernetes identity

Cluster calls are made as the Kubernetes identity mapped to the person's role (**Admin → Who can act**), so Kubernetes RBAC applies on top. Each mapping can also carry:

- **Allowed namespaces** — changes outside the list are blocked before they reach the cluster. The Apply page shows "This role can change only: …".
- **Deny cluster-scoped** — blocks changes to cluster-scoped objects.

See [Cluster Access](Cluster-Access#who-can-act).

## 3. Safety policies

**Admin → Guardrails** manages policies: lists of rules, each applying to chosen roles (or all roles when none is chosen).

```json
{ "effect": "require_confirm", "verbs": ["delete"], "resources": ["*"], "scope": "any" }
```

| Field | Values |
|---|---|
| `effect` | `deny` — block the action. `require_confirm` — allow only after explicit confirmation. (`allow` is accepted but does not override a `deny`.) |
| `verbs` | `create`, `update`, `patch`, `delete`, `deletecollection`, or `*` |
| `resources` | resource names such as `deployments`, `nodes`, or `*` |
| `scope` | `cluster`, `namespaced`, or `any` |

Policies take effect immediately. The built-in **`junior-guardrails`** policy, applied to `viewer` and `operator`:

- denies deleting nodes, namespaces, persistent volumes, storage classes, cluster roles and cluster role bindings,
- requires confirmation for every delete and for updates of deployments, statefulsets and daemonsets,
- denies changing validating/mutating webhook configurations.

Edit or replace it to fit your team; `platform-admin` is not covered by it.

## 4. Confirmations

When a rule says `require_confirm`, the API issues a **single-use token** (valid 5 minutes, bound to the person and cluster). The UI then asks for an explicit step:

- **Applying YAML** — type `APPLY`.
- **Deleting a workload or pod** — type its name.
- **Scaling, restarting, rolling back, cordoning** — a panel that first shows what the change will do.
- **Syncing or rolling back an application** — a confirmation dialog, when a rule requires it.
- **Opening a port-forward** — a confirmation, because it opens a local port on the API host.

A confirmation is only valid for the exact change it was issued for: if the manifest changes after you were asked, it is rejected.

### What a change will do

Before any of these actions, the panel lists its effect in plain words: how many pods stop, which Services and addresses stop answering, whether an autoscaler or a Git application will undo it, whether the data is kept. The same panel appears whether or not a policy asks for a confirmation. It is a prediction made at that moment. If something cannot be read, it says so.

## 5. Manifest checks

Each policy can also set how **Apply** treats common mistakes in a manifest: **Off**, **Warn** (the default) or **Block**.

| Check | Fires when |
|---|---|
| `missing-limits` | a container has no memory limit or no CPU/memory requests |
| `missing-probes` | a container with ports has no readiness check |
| `latest-tag` | an image has no fixed version |
| `privileged` | a container is privileged or uses the host's network, processes or files |
| `single-replica` | a deployment runs one replica |

When several policies apply to a person, the strictest setting wins. The checks cover the Apply page and approvals, **not** GitOps syncs: review those in Git.

## 6. Approvals

When a change is not allowed for you, or you want a second pair of eyes, choose **Ask for approval** and say why. Someone with `changes:approve` sees the request under **Trust → Approvals** with its current diff or effect, and approves or rejects it.

- The change runs **as the approver**: their permissions, their policies and their Kubernetes identity. Approving never gives anyone access the approver does not have.
- Nobody can decide on their own request, and API tokens can neither ask nor decide.
- What was reviewed is what runs: an altered request is refused.
- Requests cannot contain Secrets, because the manifest is stored with the request. Anyone who can read `changerequests` in the home cluster can read it, so keep passwords out of plain `env` values too.
- A request expires after 7 days. Closed requests are removed after 30 days; the audit log keeps the history.

Only `platform-admin` has `changes:approve` at first. Give it to a custom role for senior engineers under **Admin → Access → Roles**.

## 7. Audit

Every audited action — applies, deletes, syncs, role/user/cluster changes, denials — is written to PostgreSQL with who, what, where, when and the policy outcome. Entries name the exact object, and a refusal keeps its reason. **Trust → Audit** shows the latest entries. Syncs are recorded as `gitops:<application>` together with the person who triggered them (or `system` for automatic syncs).

## 8. GitOps-specific limits

Applications add their own guardrails — sync identity, destination limits, prune rules — described in [GitOps](GitOps#safety-model).
