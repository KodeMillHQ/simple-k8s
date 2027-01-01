# Applying YAML

**Cluster → Apply** edits and applies manifests directly, with a server-side dry run first. It needs `workloads:write`.

## The flow

1. Write or paste YAML (multiple documents separated by `---` are fine). Press **Ctrl+Space** for completion.
2. Choose the **default namespace** for documents that do not set one.
3. **Preview** (Ctrl+Enter) runs a server-side **dry run** and shows, per document, whether it will *create* or *update*, a diff, the policy decision, and advice about common mistakes (missing limits, no readiness check, `:latest`, privileged containers, a single replica).
4. Tick the documents to send and press **Apply**. If a rule requires confirmation, type `APPLY` when asked.

A document that fails its dry run, or is blocked by policy or by a [manifest check](Safety-and-Guardrails#5-manifest-checks), stops the apply — nothing is partly applied by surprise. Everything is audited.

Blocked, or not sure? **Ask for approval** sends the same file to someone who may approve it. See [Approvals](Safety-and-Guardrails#6-approvals).

## Open from cluster

Press **Open from cluster** to load existing objects into the editor instead of typing their names.

1. **Namespace** — a dropdown you can type in to filter. Recently used namespaces are listed first.
2. **Resource type** — **Service**, **Deployment**, **Ingress**, or **Custom**.
3. For **Custom**, type any kind, plural name or short name, the way you would with `kubectl`: `wg`, `hpa`, `certificates`, `ingressroute`… The list comes from the cluster's own API discovery, so it includes its custom resources, and shows each type's short names and group. Cluster-scoped types ignore the namespace.
4. The objects of that type in that namespace are listed. Filter them, tick one or more (or **Select all**), then **Open N in editor**. With content already in the editor you can choose to **add** instead of replace.

You never have to type the same thing twice. Simple K8S remembers, per cluster:

- the last namespace and resource type,
- your recent custom types, shown as one-click chips (the × forgets one),
- types you **pin** with ☆ — they stay at the top of the list.

Loaded manifests leave out `status`, `managedFields` and other bookkeeping so they are ready to edit and re-apply. **Secrets are never loaded** — their values stay in the cluster.
