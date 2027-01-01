# Releasing

Releases are driven by **Git tags**. The pipeline runs **only when a version tag is pushed** — never on branch pushes, pull requests or manually.

## Cut a release

```bash
git switch main && git pull
git tag v1.2.3
git push origin v1.2.3
```

Tags must look like `vMAJOR.MINOR.PATCH` (`v1.2.3`) or a pre-release (`v1.2.3-rc.1`).

## What the pipeline does

`.github/workflows/release.yml` runs three stages:

1. **Test** — `go vet` and `go test` for the backend, type-check and production build for the frontend, and a validity check of `docker-compose.yml`.
2. **Images** — builds and pushes three multi-architecture (`linux/amd64`, `linux/arm64`) images to GitHub Container Registry:

   | Image | Built from |
   |---|---|
   | `ghcr.io/<owner>/simple-k8s-api` | `backend/` |
   | `ghcr.io/<owner>/simple-k8s-web` | `frontend/` |
   | `ghcr.io/<owner>/simple-k8s-db` | `db/` |

   A stable tag `v1.2.3` is published as `1.2.3`, `1.2`, `1` and `latest`. A pre-release (`v1.2.3-rc.1`) is published **only** under its own tag, so `latest` never points at it. The tag is compiled into the API and shown on the **About** page.
3. **GitHub release** — creates the release with generated notes (marked *pre-release* for `-` tags) and attaches the **deployment bundle** `simple-k8s-vX.Y.Z.tar.gz`: `docker-compose.yml`, `.env.example`, `deploy/rbac.yaml` and `deploy/make-kubeconfig.sh`.

If a stage fails, nothing later runs; fix the problem, delete the tag (`git push --delete origin v1.2.3`; `git tag -d v1.2.3`) and tag again.

## Deploying a release

On the server, download the bundle from the release page (or clone the repository), then:

```bash
cp .env.example .env            # fill in the required values
echo "REGISTRY=ghcr.io/<owner-in-lowercase>" >> .env
echo "TAG=1.2.3" >> .env
docker login ghcr.io            # only if the packages are private
docker compose pull
docker compose up -d
```

See [Getting Started](Getting-Started) for the first-time steps and [Operations](Operations#upgrading) for upgrades.

## Notes

- The visibility of the images is set per package on GitHub, apart from the repository. While they are private, pulling needs `docker login ghcr.io` with a token that has `read:packages`.
- The pipeline uses the repository's built-in `GITHUB_TOKEN`; no extra secrets are required.
- To run only a subset of the tests locally before tagging, see [Development](Development#tests).
