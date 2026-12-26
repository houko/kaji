# Agent Note: Finding MCP servers in the official registry

Status: implemented

## Problem

A shared MCP server had to be typed in: its command with the right version, or its address, and the names of its headers and variables, all looked up elsewhere. Alma lists the servers of the official registry and adds one with a press.

## Decision

- "Find in the MCP directory" under the servers of the host or of a project searches registry.modelcontextprotocol.io, the registry of the Model Context Protocol project, by its published API (version 0.1). `kaji mcp search` does the same.
- **The daemon asks, only when somebody searches, and sends the text and nothing else**: no account, project or path, a client name that says nothing, and no redirect to another place. An answer may take 15 seconds and 4 MB.
- **A result is a stranger's text.** Names and descriptions lose the characters that do not show and appear as plain text, and only https addresses can be opened. Each result says who published it, which the registry checks, and shows the whole command or address of each way to use it.
- **A result fills in the form that is there already.** Nothing is saved, started or installed before the user saves it there. The test that follows saving is the one every server gets.
- **No entry can reach a secret of the user.** In a server's config `${NAME}` stands for a secret, and in a command line `$NAME` does too. An option with a "$" in any text that would reach the config is refused, and once the values are filled in, the form refuses a config that names a secret which neither its text nor a value shows.
- **A key starts empty and goes to the secret store**, under a name made of the server's and the input's (`TICKETS_HARBOR_KEY`), never over a secret there is. Secrets are also variables of every session, so a bare name from an entry, such as `PATH`, could replace one that programs read. Instead of a value the user may write the reference to a secret they have. An input counts as a key also when only its name says so.
- **The command runs what it shows**: npx, uvx, dnx or docker with one version, from the registry each of them uses anyway. An option is refused when its version is a tag or a range, when it passes the runner arguments or variables that make it take something else, or when an argument of docker could take the place of the image.
- Servers at an address come first, streamable HTTP before SSE. An entry without an option Kaji can use stays in the list and says so, with its web page.

## Alternatives considered

- **The Go types of the registry** (`github.com/modelcontextprotocol/registry`): the module is the whole registry service, 29 MB, and its requirements would raise the versions of modules the daemon shares. The few fields Kaji reads are declared in `packages/daemon/mcpdirectory`. The official Go SDK for MCP has no client for the registry.
- **The app asks the registry itself**: then the host's proxy would not count, and an app in a browser may not ask it at all.
- **A list of servers chosen by Kaji**: it would age, and Kaji would vouch for them.
- **Adding a server with one press**: the command of a stranger would run before anybody read it.

## Consequences

- The registry searches names only, from three characters on.
- Bundles to download (`mcpb`), Rust crates and packages that run as a web server of their own cannot be set up from a result.
- Optional arguments of a command are left out. They can be typed into the command before saving.
- `docker` starts an image with what its entry asks for, such as a folder or the host's network. The command shows it.

## Verification

- `packages/daemon/mcpdirectory` against a local registry: what a search sends, an answer that hangs, is huge or redirects, the options of each kind of entry, and a list of entries that must have none.
- `TestDirectoryServerGetsItsValues` and `TestValuesDoNotAddUpToASecret` in `apps/kaji/internal/state` go from an option through the form's text to the config.
- `TestKajiMcpDirectory` searches in Settings, leaves the form incomplete, then completes it and sees the server work with a key from the secret store.
