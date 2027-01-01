# Cluster Access

How Simple K8S reaches clusters, and how people are mapped to Kubernetes identities.

## Home cluster vs target clusters

See [Architecture](Architecture#the-home-cluster-and-target-clusters). In short: the **home cluster** stores Simple K8S's own resources; **target clusters** are what people manage. The home cluster is registered as a target automatically on first start.

## The RBAC the API needs

`deploy/rbac.yaml` creates, in the home cluster:

| Object | Purpose |
|---|---|
| Namespace `k8s-editor` | Holds Secrets and settings. |
| ServiceAccount `k8s-editor` | The API's identity. |
| ClusterRole `k8s-editor-home` | Full access to the `k8seditor.io` resources, create/patch of CustomResourceDefinitions (only needed while `INSTALL_CRDS=true`), and get/create of namespaces. |
| Role `k8s-editor-home` (in the namespace) | Manage Secrets and ConfigMaps **in that namespace only**. |
| ClusterRole `k8s-editor-impersonator` | `impersonate` on users, groups and service accounts — how the API acts as the people it serves. |

`deploy/make-kubeconfig.sh` applies this file and writes a self-contained kubeconfig for the service account:

```bash
./deploy/make-kubeconfig.sh [--context NAME] [--server URL] [--tls-server-name NAME] [--out FILE] [--cluster-admin]
```

## Adding clusters from the UI

Top bar → cluster dropdown → **＋ Add cluster…**, or **Settings → Cluster access → Add cluster**. You need the `clusters:manage` permission.

Two ways to connect:

- **Paste kubeconfig** (or choose a file). If it contains several contexts, pick one; it is reduced to just that context.
- **Server & token**: the API server address (`https://…`), a bearer token such as a service-account token, and the CA certificate (PEM) unless the server uses a public CA.

**Test connection** checks reachability, TLS and that the credentials are accepted (green popup with the Kubernetes version, red with the reason). A token that is valid but cannot list nodes is reported as *connected with a warning* — that is fine when users act through impersonation.

The credentials are stored as a Secret in the home cluster and are never shown again. Afterwards:

- **Rename** changes only the name shown on the website.
- **Update credentials** replaces them (e.g. a rotated token).
- **Remove** deletes the cluster entry, its stored credentials and its role mappings. It does not touch the cluster itself, and it is refused while an application still deploys there.

### What a kubeconfig must look like

Only **inline** credentials are accepted. A kubeconfig is refused if it contains:

- `exec` credential plugins or `auth-provider` plugins (they would run programs on the API host),
- file paths — `certificate-authority`, `client-certificate`, `client-key`, `tokenFile` — embed the data instead,
- `proxy-url`, `username`/`password`, or impersonation settings,
- an `http://` server address (only `https` is allowed),
- `insecure-skip-tls-verify` — unless you explicitly tick **Skip TLS verification**.

`kubectl config view --raw --flatten --minify` prints a kubeconfig that satisfies these rules.

### Permissions on the target cluster

Users reach a cluster by **impersonation**, so the identity you register needs the `impersonate` permission there (the `k8s-editor-impersonator` ClusterRole in `deploy/rbac.yaml` is a ready-made rule) plus whatever the dashboard should do without an impersonated identity (see below).

## Kubeconfig contexts on the API host

A kubeconfig file on the API host (the mounted `KUBECONFIG`) can also provide clusters. **Settings → Cluster access → Contexts** lists them; **Add cluster** registers one. **Change path** and **Reload** manage the file location. This is the usual mode when running the API directly rather than in Docker.

## Who can act

**Admin → Who can act** maps a **dashboard role** to a **Kubernetes identity** per cluster:

| Field | Meaning |
|---|---|
| Kubernetes user / groups | The identity the API impersonates for people holding the role. Groups need a username: a mapping with groups only is refused, because Kubernetes cannot impersonate groups alone. |
| Allowed namespaces | Optional allow-list; actions elsewhere are blocked. Empty = no restriction. |
| Deny cluster-scoped | Block changes to cluster-scoped objects (nodes, namespaces, CRDs…). |

Create matching `RoleBinding`s in Kubernetes for each identity with **least privilege** — Kubernetes remains the final authority. If a person holds several roles with mappings on the same cluster, the one with the alphabetically first role name is used.

### Who acts when nobody is mapped

If a person's roles have **no mapping** on a cluster, or the mapping has **no username**, the API acts with **its own credentials** for that cluster. What that allows depends on what you granted the service account:

- **Default** (`make-kubeconfig.sh` without flags): the service account can only manage Simple K8S's own resources — unmapped users can see and change very little.
- **With `--cluster-admin`**: unmapped users act as cluster-admin, limited only by their dashboard permissions and safety policies.

Mappings saved by an older version with groups but no username keep working this way. **Who can act** marks them; edit each one and add a username.

For production, prefer mapping every role explicitly and keep the service account narrow.
