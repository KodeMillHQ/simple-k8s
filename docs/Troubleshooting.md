# Troubleshooting

Find your symptom, then the likely cause. For anything else, `docker compose logs api` is the first place to look.

## Starting the stack

| Symptom | Cause and fix |
|---|---|
| `required variable JWT_SECRET is missing a value` (or `POSTGRES_PASSWORD`, `KUBECONFIG_FILE`) | Set it in `.env`. These three are required — see [Configuration](Configuration). |
| `api` exits: `JWT_SECRET must be set to a random value of at least 32 characters` | Production mode refuses weak secrets. `openssl rand -hex 32`. |
| `api` exits: `informer … did not sync (are the CRDs installed and RBAC granted?)` | The API's identity lacks permission on the `k8seditor.io` resources, or `INSTALL_CRDS=false` and the CRDs are not installed. Re-run `deploy/make-kubeconfig.sh`, or install the CRDs. |
| `api` exits: `install CRDs: … forbidden` | The kubeconfig user cannot create CustomResourceDefinitions. Use the generated kubeconfig, or install them yourself and set `INSTALL_CRDS=false`. |
| `api` exits connecting to the cluster, `x509: certificate is valid for …, not host.docker.internal` | The server name differs from the certificate. Re-run the script with `--tls-server-name kubernetes` (or a name in the certificate). |
| `api` cannot reach the cluster at `127.0.0.1` | Inside a container `127.0.0.1` is the container. Use `--server https://host.docker.internal:<port>` (Compose already maps `host.docker.internal`). |
| `web` is unhealthy | `docker compose logs web`. If you changed the compose file: nginx must be able to write `/etc/nginx/conf.d` (a tmpfs owned by uid 101). |
| Published port unreachable from the host, container healthy | Check for a firewall or VPN that intercepts Docker's bridge network (for example Cloudflare WARP routing bridge traffic into a tunnel). Binding the proxy to the container network avoids it. |

## Signing in

| Symptom | Cause and fix |
|---|---|
| `already bootstrapped` | A user already exists; sign in, or delete the user resources to start over. |
| `invalid credentials` | Wrong email or password. An administrator can reset a password under **Access → People**. |
| SSO: `invalid state`, `email claim required` | The login took more than 10 minutes, the API restarted mid-login, or the provider does not return `email`. Check the scopes (`openid email profile`). |
| SSO redirects to `localhost` | Set `PUBLIC_URL` to the real address and make `OIDC_REDIRECT_URL` match what the provider has registered. |

## Clusters

| Symptom | Cause and fix |
|---|---|
| The cluster dropdown is empty | No cluster is registered yet. Add one: **Settings → Cluster access**. (The home cluster is registered automatically on first start.) |
| **Test connection**: `cannot reach the cluster` | Wrong address or network path from the **API container**, or a TLS name mismatch (use the CA certificate field). |
| **Test connection**: `the cluster rejected these credentials (401)` | Expired or wrong token / client certificate. |
| *Connected, but this identity cannot list nodes* | A warning, not an error: fine when people act through impersonation. |
| Kubeconfig refused: `exec credential plugins are not supported` and similar | See [accepted kubeconfigs](Cluster-Access#what-a-kubeconfig-must-look-like). Generate a flattened one with `kubectl config view --raw --flatten --minify`, or use a service-account token. |
| `no cluster role mapping for your dashboard role` | The person's roles have no mapping on that cluster and the policy needs one. Add it under **Who can act**. |
| `namespace "x" is not in your allow list` | The role's mapping restricts namespaces; ask an administrator to widen it. |
| Actions fail with `forbidden` from Kubernetes | The mapped Kubernetes identity lacks RBAC for that action — add a `RoleBinding` for it in the cluster. |
| Cannot remove a cluster: `application "x" still deploys to this cluster` | Delete or move the application first. |

## Something is broken in the cluster

Start at **Overview → Needs attention**: it lists crashing pods, images that cannot be downloaded, pods no node can run, stuck rollouts, failed jobs, missing volumes and unhealthy nodes, worst first. Open an item to read **Why is this broken?**, with the evidence and what to try. "Not checked" under the list names what your Kubernetes identity may not read.

To undo a bad change, open the workload and choose **Roll back**: pick a revision, read the diff, confirm. Only the pod template goes back; ConfigMaps, Secrets, data and the replica count stay as they are. A workload deployed by a Git application is rolled back from the application instead.

## GitOps

| Symptom | Cause and fix |
|---|---|
| Repository test: `authentication required` | Missing or wrong token/password for an HTTPS repository. |
| Repository test: `ssh: handshake failed … unable to authenticate` | The deploy key is not registered at the Git host, or is the wrong key. |
| `ssh host key verification: provide known_hosts…` | Add a `known_hosts` entry to the credential, or explicitly skip verification. |
| Application: `revision "x" not found` | Branch, tag or commit does not exist in the repository. |
| Application: `path "x" not found in repository at this revision` | Wrong path, or the directory does not exist at that revision. |
| `manifest rejected: … not the destination "ns"` | A manifest targets another namespace. Fix the manifest, or have an administrator add the namespace to the application's allowed list. |
| `manifest rejected: cluster-scoped … is not allowed` | The application contains CRDs/ClusterRoles etc. An administrator can enable cluster-scoped resources for it. |
| `kind not registered yet (CRD pending)` | A custom resource appears in the same sync as its CRD; it is applied after the CRD (usually resolves within one sync). |
| `dry-run failed: … forbidden` | The sync identity lacks RBAC for that resource in the destination. |
| `blocked by policy: …` | A safety policy denies it for the person who pressed **Sync**. |
| `a sync for this application is already running` (409) | Wait for the running sync to finish. |
| Automated sync does nothing after a rollback | Rollback turns automated sync off on purpose; re-enable it under **Settings**. |
| Webhook returns 401 | Wrong or missing secret, or the repository name in the URL does not match. |
| Logs/events stop after a minute | A reverse proxy is buffering or timing out streams. See [Operations](Operations#putting-it-online). |

## Still stuck?

Collect `docker compose ps`, the relevant `docker compose logs`, and the version from **About**, then contact KodeMill through <https://kodemill.com/contact/>.
