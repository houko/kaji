# Kaji

## Monorepo Layout

Kaji is a Go workspace (`go.work`) monorepo with independent modules under `apps/` and `packages/`:

- `apps/kaji/mobile`: The app for iOS, Android and a phone's browser, an NSGo project in the module of `apps/kaji` with the shared code of its `internal/`. Terminals, scripts and file editing stay out of it.
- `apps/kaji`: NSGo app for macOS, Windows, Linux and a computer's browser (`nsgo.yaml`, `assets/`, `locales/`, `resources/`, `internal/`). Declares `tool github.com/nsgo-dev/nsgo/cmd/nsgo`.
- `apps/cli`: Standalone `kaji` CLI and daemon runner (also bundled into desktop builds as `kaji-cli` via `apps/kaji/nsgo.yaml`).
- `apps/site`: Official Kaji website built with TanStack Start/Router/Query, Tailwind CSS v4, and Vite+ (`vp`).
- `packages/protocol`: Wire protocol types, codecs, and shared `diffrank` subpackage.
- `packages/sshtunnel`: SSH tunnel transport and remote host bootstrap.
- `packages/relay`: Embedded Tailscale node, AnyTLS client, end-to-end encryption and pairing offers.
- `packages/client`: Go client SDK and WebSocket driver.
- `packages/daemon`: Pure-Go self-hosted daemon and its subsystems.

## Dependencies

- Use a mature third-party library wherever one exists instead of writing your own: parsers (shell, cron, dates, semver, diff, gitignore, markdown), protocols and clients, process and system stats, search, caches and similar infrastructure. Do not hand-write an implementation to avoid adding a dependency.
- Prefer a dependency that is already in the workspace module's `go.mod`, then a maintained, permissively licensed, pure Go module. Use NSGo's own API when the framework already provides the capability.
- Brand logos for AI providers and agents come from `github.com/yldm-ai/ai-logo/nsgo`.
- List every new module in the pull request with its version and what it is used for.

## Decision Notes

- Before you change a design, search `.agents/notes` for the module or mechanism (`rg --hidden <keyword> .agents/notes`), so that a rejected path is not taken again.
- A non-trivial change (behavior, architecture, a contract between modules, tooling, test strategy, or a wire, disk or configuration format) carries a note in the same pull request, written as `.agents/skills/write-notes-like-deepseek/SKILL.md` describes. When a note already owns the decision, update that note instead.
- Formatting, renames, dependency patches and fixes that the diff explains by itself need none.
- Run `make verify-notes` after you write or change a note.

## Release Notes

- A pull request with a change that users can see adds one plain sentence about it to the newest section of `apps/kaji/internal/changelog/CHANGELOG.md`, which the app shows as "What's new".
- A new section belongs to a new MAJOR.MINOR.PATCH in `apps/kaji/nsgo.yaml` and `apps/kaji/mobile/nsgo.yaml`, and the app then opens "What's new" once by itself. Releases that only raise BUILD do not open it.
