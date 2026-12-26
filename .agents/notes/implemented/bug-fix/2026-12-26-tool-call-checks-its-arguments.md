# Agent Note: tool_call checks its arguments like a direct call

Status: implemented

## Problem

Sessions reach most Kaji tools through `tool_search` and `tool_call`. The SDK holds the arguments of a tool that is called directly to the tool's schema, but `tool_call` only decoded them. A misspelled or missing argument was dropped without a word, and the tool ran with an empty value: a reply went to nobody, or a filter that the model had asked for was not applied. The model had no reason to correct itself.

## Decision

`tool_call` validates the arguments against the schema that `tool_search` shows, before the tool runs. A mismatch is a tool error that names the tool and the argument. The resolved schema of each input type is kept, so a call costs one more decoding of its arguments.

## Alternatives considered

- **Decode with `DisallowUnknownFields`**: it finds a misspelled argument but not a missing one or a wrong value of an enumeration, and its messages differ from those of a direct call.
- **Check for empty values in each tool**: every new tool would have to remember it.

## Consequences

- A call that carries an unknown argument now fails instead of running without it. Models that relied on that see the error and call again.
- Omitted arguments still mean an empty object, so tools without required arguments work as before.
