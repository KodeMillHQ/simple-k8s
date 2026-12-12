# Security policy

## Reporting a vulnerability

Please **do not open a public issue** for a security problem.

Report it privately:

- **GitHub:** use *Security → Report a vulnerability* on this repository (private vulnerability reporting), or
- **KodeMill:** <https://kodemill.com/.well-known/security.txt> or <https://kodemill.com/contact/>.

Include what you found, how to reproduce it, the version (shown on the **About** page) and, if you can, the impact. We aim to acknowledge reports within a few working days and will keep you updated until it is fixed. Please give us a reasonable chance to release a fix before you disclose publicly.

## Supported versions

Security fixes go into the latest release. Please reproduce on the latest version before reporting.

## What to read first

[docs/Security.md](docs/Security.md) describes the security model (Kubernetes RBAC as the final authority, write-only secrets, audit log) and a hardening checklist for running Simple K8S.
