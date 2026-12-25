# Agent Note: MCP servers are shared by all sessions

Status: implemented

## Problem

An MCP server reached a session only through its own configuration or through a profile, whose servers are a block of JSON. A person who wanted one server everywhere had to repeat it in every profile, or in the configuration of every agent, each with a format of its own.

## Decision

The daemon keeps a list of MCP servers for itself and one for each project (`store/mcp_servers.go`) and adds them to every turn of a session whose agent takes MCP servers (`turnMcpServers`).

- **The nearer configuration wins by name**: a session's own servers and those of its profile, then the project's, then the daemon's. A project turns off one of the daemon's by a disabled server of the same name.
- **The list is read for each turn, not copied into the session**, so a change reaches the sessions that already exist with their next turn. A profile is copied at the start because it says how one session was set up; this list says what the machine offers.
- **Credentials are Kaji's secrets**, named as `${NAME}`. They are filled in when a turn starts, so neither the list nor a client holds them, and they are masked in the timeline like any secret of the workspace. A client that may not change the list sees the command, the host of the URL and the names of variables and headers, without arguments, paths and values, in case somebody wrote a credential there.
- **Changing or testing a server needs the permission to manage its scope**, as for secrets, since a server can be a command that the daemon's machine runs.
- **A test does what a session's agent does**: it starts or reaches the server from the project's directory with the same secrets and lists its tools. The app tests a server right after saving it.
- **An agent that takes no MCP servers goes without them silently.** Servers a session was configured with are reported there; nobody chose these for that session.

## Alternatives considered

- **Keep the list in `config.yaml`**: it is broadcast to clients as a whole and has no place for projects.
- **Write the servers into each agent's own configuration**: they would also apply outside Kaji, and every agent has its own file and format.
- **Read `.mcp.json` of the project**: Claude Code does so already after asking the user whether to trust it. Doing it for every agent would run commands from a repository without that question.
- **Signing in with OAuth and a registry of servers**: left out until the list is in use.

## Consequences

- A server that an agent also has in its own configuration under another name appears twice. When both have the same name, the agent decides which one applies.
- A server that does not start costs the agent its own waiting time at the start of a turn.

## Verification

`TestSharedMcpServers` covers saving, testing, secrets, projects and permissions against a real MCP server, `TestSharedMcpServersReachEverySession` what a session gets, `TestCLIManagesSharedMcpServers` the command line and `TestKajiSharedMcpServers` the settings page.
