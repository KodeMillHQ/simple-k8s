# Getting Started

This page takes you from nothing to a running Simple K8S with a first application deployed from Git. It uses Docker Compose; allow about 15 minutes.

## What you need

- **Docker** with the Compose plugin, on the machine that will run Simple K8S.
- A **Kubernetes cluster** to use as the *home cluster*, and `kubectl` access to it for one setup command. The home cluster stores users, roles, repositories and applications as custom resources. It can also be a deployment target.
- A way to reach that cluster's API server **from inside a container** (see step 2).

## 1. Get the files

Clone the repository, or download the *deployment bundle* attached to a [release](Releasing) (`docker-compose.yml`, `.env.example`, `deploy/rbac.yaml`, `deploy/make-kubeconfig.sh`).

## 2. Give the API access to the home cluster

The API reads a kubeconfig. Do not mount your personal one: its certificate paths do not exist inside the container and it carries your own privileges. Generate a dedicated, self-contained one:

```bash
./deploy/make-kubeconfig.sh
```

This applies [`deploy/rbac.yaml`](Cluster-Access#the-rbac-the-api-needs) (a namespace, a service account and only the permissions the API needs) and writes `deploy/k8s-editor.kubeconfig` (mode 600, git-ignored).

| Situation | Add these flags |
|---|---|
| The cluster API is reachable from containers at the address in your kubeconfig | none |
| The API server runs on the Docker host itself (k3s/kind on the same machine) | `--server https://host.docker.internal:6443 --tls-server-name kubernetes` |
| You use several kubectl contexts | `--context <name>` |
| Dashboard users without a role mapping should act through the API's own credentials | `--cluster-admin` — read [Cluster Access](Cluster-Access#who-acts-when-nobody-is-mapped) first |

## 3. Configure

```bash
cp .env.example .env
openssl rand -hex 32     # → JWT_SECRET
openssl rand -hex 16     # → POSTGRES_PASSWORD
```

Edit `.env` and set the three required values:

```
POSTGRES_PASSWORD=<random>
JWT_SECRET=<random, at least 32 characters>
KUBECONFIG_FILE=./deploy/k8s-editor.kubeconfig
```

Set `PUBLIC_URL` to the address people will type in the browser (default `http://localhost:8080`). Every setting is explained in [Configuration](Configuration).

## 4. Start

```bash
docker compose up -d --build
docker compose ps            # api, db and web should become "healthy"
```

On first start the API installs its custom resource definitions in the home cluster, creates its namespace, seeds the default roles and policy, and registers the home cluster as the first deployment target.

## 5. Create the first administrator

Open `http://localhost:8080`. Choose **First install? Bootstrap admin** and create the account. This works **only while no user exists** — do it immediately after the first start, before exposing the site.

## 6. Add another cluster (optional)

Use the top-bar cluster dropdown → **＋ Add cluster…**, or **Settings → Cluster access → Add cluster**. Paste a kubeconfig or enter a server address and token, press **Test connection**, then **Add cluster**. Details: [Cluster Access](Cluster-Access#adding-clusters-from-the-ui).

## 7. Deploy your first application

1. **Settings → Credentials** (skip for public repositories): save an SSH deploy key or a username/token once.
2. **GitOps → Repositories → Connect repository**: enter the URL, pick the credential, then use **Test** to see the branches.
3. **GitOps → Applications → New application**: choose the repository, revision (`main`), the path that holds your manifests, the manifest type (plain YAML, Kustomize or Helm), the destination cluster and namespace, and the **sync identity** (the Kubernetes user/groups the app is applied as).
4. Press **Sync**. The **Resources** tab shows the live tree and health; **Events** and **Logs** stream live.

Turn on **Automated sync** later so new commits deploy without a click. See [GitOps](GitOps).

## Next steps

- Create people and roles: [Users, Roles and SSO](Users-Roles-and-SSO).
- Map roles to Kubernetes identities under **Who can act**: [Cluster Access](Cluster-Access#who-can-act).
- Put TLS in front before going online: [Operations](Operations#putting-it-online).
