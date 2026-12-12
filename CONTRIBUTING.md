# Contributing to Simple K8S

Thanks for helping. Bug reports, fixes and documentation improvements are welcome. For a larger change, open an issue first so we can agree on the approach before you spend time on it.

By contributing you agree that your contribution is licensed under the [Apache License 2.0](LICENSE), the same as the project.

## Set up

See [docs/Development.md](docs/Development.md). In short:

```bash
make db    # PostgreSQL (docker-compose.dev.yml)
make api   # API on :8080; your current kubeconfig context is the home cluster
make ui    # UI on :5173
```

Use a throwaway cluster (k3s or kind): the API installs the `k8seditor.io` CRDs into its home cluster.

## Before you open a pull request

```bash
make test                    # Go vet-clean, unit tests (no cluster needed)
cd frontend && npm run build # type-checks and builds the UI
```

- Keep a change focused; add or update a test when you fix a bug or change behaviour.
- Anything that changes who can do what (roles, policies, impersonation, secrets) needs a test, and every refusal should be audited.
- Never commit secrets, kubeconfigs or `.env` files. Run `betterleaks git .` if you have it; the repo ships a `.betterleaks.toml`.
- The end-to-end GitOps tests (`make e2e`) install CRDs and create namespaces, so run them **only** against a disposable cluster.
- Update the docs in `docs/` when behaviour or configuration changes.

## Security issues

Do not open a public issue. See [SECURITY.md](SECURITY.md).

## Credit

Redistributions must keep the [NOTICE](NOTICE) file, which credits KodeMill (see section 4(d) of the license).
