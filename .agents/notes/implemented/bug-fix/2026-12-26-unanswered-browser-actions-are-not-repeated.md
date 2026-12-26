# Agent Note: A browser action without an answer is not offered for another try

Status: implemented

## Problem

A browser command that timed out, was cancelled or lost its host was reported with `retryable: true` and "Try again". The app may have run it all the same, or may run it after the broker stopped waiting, since its own steps can take longer than the broker's 15 seconds. A session that followed the advice clicked twice, which can submit a form or an order twice.

## Decision

Once a command was given to the host, only commands that read (`list_tabs`, `snapshot`, `wait`, `screenshot`, `logs`) are retryable. For every other one the failure says that it may have run and that the page has to be checked first.

- **Unknown commands count as actions**, so a new command is safe before anyone classifies it.
- **Failures before the host got the command stay retryable**, such as no connected host, because nothing can have happened.

## Alternatives considered

- **A longer timeout**: it makes the case rarer, not safe, and a session waits longer for a host that is gone.
- **Let the host drop a repeated command**: a repeated click is a new request with a new ID, which the host cannot tell from an intended second click.
- **Count scrolling, hovering and resizing as harmless**: a second scroll moves further and hovering can open a menu. Checking the page costs one snapshot.

## Consequences

- A session needs one more call after a timeout of an action.

## Verification

`TestUnansweredActionIsNotRetryable` in `packages/daemon/browsertools` covers a timeout, a cancelled call and a lost host for reading and acting commands.
