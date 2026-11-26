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
- **Deleting a workload** — type its name.
- **Syncing or rolling back an application** — a confirmation dialog, when a rule requires it.
- **Opening a port-forward** — a confirmation, because it opens a local port on the API host.

A confirmation is only valid for the exact change it was issued for: if the manifest changes after you were asked, it is rejected.

## 5. Audit

Every audited action — applies, deletes, syncs, role/user/cluster changes, denials — is written to PostgreSQL with who, what, where, when and the policy outcome. **Trust → Audit** shows the latest entries. Syncs are recorded as `gitops:<application>` together with the person who triggered them (or `system` for automatic syncs).

## 6. GitOps-specific limits

Applications add their own guardrails — sync identity, destination limits, prune rules — described in [GitOps](GitOps#safety-model).
