# Agent Note: Side chats only read unless allowed more

Status: implemented

## Problem

A side chat is a question beside a session that goes on working in the same directory. It took over the session's permission mode, so a question asked beside a session with full access could edit the files that session was working on.

## Decision

- **A side chat starts held to reading** (`SessionSnapshot.ReadOnly`). One switch, "Allow changes", in its message box on a computer and above it on a phone, lifts that for this side chat alone; its permission mode then applies as before. The command line has `kaji session side-chat --allow-changes` and `kaji session update --read-only`.
- **The daemon holds the limit**, not the app. It tells each harness in the way that harness offers, and refuses what still asks for permission (`session/read_only.go`): commands known to change nothing go on without a question, everything else that is not a read is refused with a reason the agent can pass on. Kaji's own tools check it on each call, so the switch also counts for a connection that is already open.
- **How each agent is held**: Claude Code loses its tools that write files or run commands, also for its subagents and against the user's own allow rules. Codex runs in its read-only sandbox. OpenCode, Muse and other ACP agents run in their planning or read-only mode, and Kaji writes no file and starts no command for them. Pi and Oh My Pi get only their reading tools. Kaji's own agent may run only commands known to change nothing.
- **Detaching a side chat lifts the limit**, since the session it becomes has no such switch.

## What cannot be held

- An ACP agent that has neither a planning mode nor a mode that asks, and works with its own tools without asking Kaji.
- NSGo Bot, which works on its own computer.
- Tools of the user's other MCP servers where the agent does not ask before it uses them: Codex, and Claude Code for tools the user allowed in its settings.

## Alternatives considered

- **Plan mode for side chats**: agents then write plans and ask to leave the mode, where an answer was wanted.
- **A label instead of a field**: every client may change labels, and an old one would drop the limit without knowing it.

## Consequences

- Side chats from before keep what they were allowed, and an older app starts side chats that only read without showing the switch.
- An app that is newer than the daemon says so when the switch has no effect.
- Held back again in the middle of a turn, an agent with full access finishes that turn as it began, since it asks for nothing; the next turn is held.
