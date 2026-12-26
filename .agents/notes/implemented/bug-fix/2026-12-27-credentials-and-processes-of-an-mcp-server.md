# Agent Note: Credentials and processes of an MCP server

Status: implemented

## Problem

The daemon reaches MCP servers itself to test them and for agents that have no client of their own. Two things went wrong there.

The headers of a server, which often hold its key, were added to every request below the HTTP client. A client drops credentials when a server redirects it to another one, but these were put back on each hop, so whoever a server redirected to got its key.

A server that a command starts often runs beside or below that command, as with a wrapper script or a package runner. Ending the connection ended the command only, so each press of Test could leave a server running.

## Decision

The headers go only to the scheme and host of the saved address, or to https on the same host.

A server of type stdio gets its own process group, and the group ends with the connection. The command still has the time of the protocol to end by itself first.

## Alternatives considered

- **Refuse redirects**: servers move, and a redirect to a server that needs no key works.
- **Set the headers on each request instead of in the transport**: the client of the protocol makes the requests and has no place for them.

## Consequences

A server that redirects to another host and expects its key there is refused by that host. Its address has to be saved as it is now.

## Verification required

`TestMCPCredentialsStayWithTheirServer` tests a server and one that redirects to it and looks at the headers that arrive. `TestMCPServerLeavesNoProcessBehind` tests a script that starts a process and never answers.
