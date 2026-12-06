# Kaji

## Monorepo Layout

Kaji is a Go workspace (`go.work`) monorepo with independent modules under `apps/` and `packages/`:

- `apps/kaji`: Cross-platform NSGo app (`nsgo.yaml`, `assets/`, `locales/`, `resources/`, `internal/`). Declares `tool github.com/nsgo-dev/nsgo/cmd/nsgo`.
- `apps/cli`: Standalone `kaji` CLI and daemon runner (also bundled into desktop builds as `kaji-cli` via `apps/kaji/nsgo.yaml`).
- `apps/site`: Official Kaji website built with TanStack Start/Router/Query/Table/Virtual, Tailwind CSS v4, and Vite+ (`vp`).
- `packages/protocol`: Wire protocol types, codecs, and shared `diffrank` subpackage.
- `packages/sshtunnel`: SSH tunnel transport and remote host bootstrap.
- `packages/relay`: End-to-end encrypted relay crypto and pairing offers.
- `packages/client`: Go client SDK and WebSocket driver.
- `packages/daemon`: Pure-Go self-hosted daemon and its subsystems.

## Dependencies

- Use a mature third-party library wherever one exists instead of writing your own: parsers (shell, cron, dates, semver, diff, gitignore, markdown), protocols and clients, process and system stats, search, caches and similar infrastructure. Do not hand-write an implementation to avoid adding a dependency.
- Prefer a dependency that is already in the workspace module's `go.mod`, then a maintained, permissively licensed, pure Go module. Use NSGo's own API when the framework already provides the capability.
- Brand logos for AI providers and agents come from `github.com/yldm-tech/ai-logo/nsgo`.
- List every new module in the pull request with its version and what it is used for.
