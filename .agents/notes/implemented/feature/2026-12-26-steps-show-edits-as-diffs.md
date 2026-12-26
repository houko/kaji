# Agent Note: Steps show edits as diffs

Status: implemented

## Problem

An opened step of a conversation showed an edit as its old text and its new text one after the other, without color. Edits of Codex and of agents that speak ACP showed nothing at all: they report a diff in a shape of their own, which the daemon dropped. A tool that left no output could not be opened, although what it was asked is just what one wants to know then.

## Decision

- **An opened edit is a colored diff**, in the conversation on a computer and on the page of a step on a phone, with what the tool said under it. A written file is new as a whole. It has no line numbers, because an edit does not say where in the file it is.
- **The daemon turns the diffs of Codex and ACP into the old and the new text** every client already knows (`providers/edit_parts.go`), so the count of changed lines, the details and older apps gain from it as well. Several places of a file stand under each other with a mark between them, several files under their names, and what does not fit a step's budget is left out with the same mark.
- **A tool that left nothing shows its input** as it was given.

## Alternatives considered

- **A field for a unified diff in the protocol**: older apps would go on showing nothing, and every place that counts or shows an edit would need two ways.
- **Always open edits**: the conversation is there for the answer, and the page of changes shows the outcome of all edits together.

## Consequences

- A long diff on a computer scrolls inside the step after 320 points, so it does not push the answer away.
- Steps that were recorded before stay without a diff where the agent's report was dropped.
