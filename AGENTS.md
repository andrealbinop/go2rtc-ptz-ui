# AGENTS.md

Operational rules for AI coding agents working in `go2rtc-ptz-ui`.

## Git & Contribution Rules

- **Read and honor [CONTRIBUTING.md](CONTRIBUTING.md)** before any Git write operation (staging, committing, branching, pushing, or opening PRs).
- **Never push or merge directly to `main`.** All changes must go through a feature branch and a pull request with human approval.
- **Commit messages:** Write every commit message to a temporary file and pass it via `git commit -F <file>` so `.githooks/commit-msg` validates it cleanly. Never pass `--no-verify`.
- **Do not leak secrets:** Never commit credentials, camera IPs, hostnames, or real `go2rtc.yaml` files.

## Verification

After making code or container changes, run:

```sh
go vet ./...
go test -race ./...
```

When modifying `Dockerfile`, container assets, or build configuration, also validate the container build (when Docker is available):

```sh
docker build -t go2rtc-ptz-ui:dev .
```
