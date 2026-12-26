# Agent Note: Signing in to MCP servers

Status: implemented

## Problem

Many hosted MCP servers give no key to paste and ask for an OAuth sign-in instead. A shared server of that kind could not be used: its test failed, and an agent that knows OAuth started a sign-in of its own, for itself alone.

## Decision

- The test of a server says that it asks for a sign-in, and its row then offers one; `kaji mcp login` and `kaji mcp logout` do the same. The protocol is the official Go SDK's (`auth.AuthorizationCodeHandler`): it finds the service, registers Kaji there and exchanges the code with PKCE.
- **The browser returns to the client, not to the daemon.** The client serves an address on its own computer for the time of the sign-in and hands the daemon what the browser brought, so a server of a remote host is signed in to from where the browser is.
- The daemon keeps the client registration and the tokens sealed in its secret store, for the server's scope and name and for exactly one address. A server moved to another address, by a mistake or on purpose, does not get them.
- **A session never holds the token.** It gets an address of the daemon (`/mcp/servers/<scope>/<name>`) with its own credential, and the daemon passes each request on with a token that still works. So a turn may outlast a token, all agents use one sign-in, and a refresh token that works a single time is used by one process only.
- That address follows the settings of the session's workspace at each request: a server that is off for its project, or that a project's own server of the same name replaces, answers 404.
- The use of a sign-in is serialized for each server by itself, so a service that hangs holds up nobody else. A renewal goes on when the request that began it is given up, since the service may have used up the old refresh token, and signing out waits for it.
- A token the server refuses early is renewed for the next call. When it cannot be renewed the sign-in is dropped, the session is told so in the error, and the refusal itself is not passed on, since an agent would answer it with a sign-in of its own.

## Alternatives considered

- **Hand the token to the agent as a header, as for a secret**: it would run out during a long turn, and the agent could print it.
- **Let every agent sign in by itself**: each has its own way, some have none, and a session on another computer cannot open a browser.
- **A callback at the daemon, as for Google Workspace**: it works only when the browser runs on the daemon's computer.

## Consequences

- Only servers whose service lets a client register itself can be signed in to. GitHub's does not; it takes a token as a header.
- Servers of type `sse` cannot be signed in to: they name the address for messages themselves, which would lead past the daemon.
- Signing in needs a computer: a phone's browser cannot return to the app this way. Sessions controlled from a phone use the sign-in like any other.

## Verification

- `packages/daemon/mcp/signintest` is a server with a sign-in for tests. `TestSignInToMcpServer` goes through refusal, sign-in, a session's calls, early expiry, the end of a sign-in, signing out and a changed address, and looks for the token in what clients and sessions get, and has a project turn the server off. `TestHangingSignInHoldsUpNoOtherServer` lets one service hang. `TestCLIManagesSharedMcpServers` covers the commands and `TestKajiSharedMcpServers` the settings page.
