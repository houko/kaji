# Agent Note: What an MCP server can do shows under it

Status: implemented

## Problem

The test of an MCP server said only how many tools it has. Whether it is the right one, and which of its tools an agent will see, stayed hidden, although the daemon had read the list.

## Decision

- `McpServerTestResponse.details` holds each tool with its name and description. `tools` keeps the names, so older apps work as before, and a newer app shows the names alone with an older daemon.
- The list is folded under the server's row in Settings and in a project's settings, and opens with the arrow that appears once a test or a sign-in succeeded.
- A description is the server's own text, often instructions for a model. It is put on one line, cut after 1000 characters, freed of the secrets the server was given, and shown in three lines at most.
- `kaji mcp test` prints the same, in full.

## Alternatives considered

- Listing the tools as soon as the settings open: that starts every server each time.

## Consequences

- The list is as old as the last test and is not kept: servers are not started only to show it.

## Verification

- `packages/daemon/server/mcp_servers_test.go` checks the description, `TestKajiSharedMcpServers` opens and closes the list.
