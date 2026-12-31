# Project instructions for Copilot

Read [`AGENTS.md`](../AGENTS.md) at the repository root before making changes.
It is the source of truth for the current codebase; this file only points to it
so the two cannot drift apart. When working under `web/`, also read
[`web/AGENTS.md`](../web/AGENTS.md). Follow
[`.github/pull_request_template.md`](pull_request_template.md) when creating or
updating a pull request.

## Current shape

- Backend: Go only. The OSS server entrypoint is `cmd/ragflow_server.go`, the
  CLI entrypoint is `cmd/ragflow-cli.go`, and application code lives in
  `internal/`. Do not reintroduce a Python server or a dual-backend path.
- Frontend: React + TypeScript + Vite in `web/`.
- `sdk/python/` is a supported Python client, and `test/` holds the Python
  SDK/API test suite run against the Go backend.
- `docker/` holds the compose files and `docs/` the user documentation.
- Treat `stub.go`, `ee_stub.go`, other enterprise `*_stub.go` files, and
  `web/src/ee-stub/` as protected extension points: do not refactor, rename,
  move, or delete them during OSS work.

## Validation

- Backend: run the narrowest package-scoped test through the build script,
  e.g. `bash build.sh --test ./internal/handler/...`. Do not default to raw
  `go test` or `go build`; they miss the CGO flags and native static libraries
  that `build.sh` wires up.
- Frontend: from `web/`, run the matching `npm run lint`, `npm run type-check`,
  or `npm run test` for the touched code.
- Keep changes small and local, and add or adjust tests for behavior changes.
