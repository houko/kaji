# Kaji

## Dependencies

- Use a mature third-party library wherever one exists instead of writing your own: parsers (shell, cron, dates, semver, diff, gitignore, markdown), protocols and clients, process and system stats, search, caches and similar infrastructure. Do not hand-write an implementation to avoid adding a dependency.
- Prefer a dependency that is already in `go.mod`, then a maintained, permissively licensed, pure Go module. Use NSGo's own API when the framework already provides the capability.
- Brand logos for AI providers and agents come from `github.com/yldm-tech/ai-logo/nsgo`.
- List every new module in the pull request with its version and what it is used for.
