# Agent Note: Follow-up work for a child wakes the parent

Status: implemented

## Problem

A finish subscription lasts for one end. `create_session` and `send_session_prompt` subscribe the caller, `send_session_message` and `kaji send --no-wait` did not, although the kaji skill promises a message for every session the caller sent work to. A parent that gave its child a second round ended its turn and waited for nothing. The advisor and committee skills told agents to block in `wait_for_session` for up to half an hour instead, against the kaji skill.

## Decision

- `send_session_message` and `kaji send --no-wait` subscribe the sender when the recipient is its own child. A group address resolves to own children only, so it always subscribes.
- A message forwarded to a connected host and `kaji send --on` do not subscribe: that daemon does not know the sender.
- `--notify=false` turns it off, `--notify` still follows any session. A `kaji send` that waits does not subscribe, since it prints the end itself.
- The bundled skills say to end the turn and let the message come. They are installed for the agents a user runs outside Kaji too, which no message reaches, so they also say to wait where `gather_sessions` is missing.
- `kaji-help` says per platform what a restart does to running turns.

## Alternatives considered

- **Subscribe to every recipient, as `send_session_prompt` does**: one rule for both tools. A child that reports to its parent with this tool would follow the parent and be woken by the parent's next end, for no work of its own.
- **Remove `send_session_message`**: nothing left to differ. Its remote form and its use by existing skills and sessions would break.

## Consequences

- A tool or command that sends work to a child has to subscribe the sender, or say that it does not.

## Verification

`followups_test.go` runs a second round for one child and for a group and counts the messages the parent gets, and has a child report to its parent. `send_follow_test.go` does the same through the command line.
