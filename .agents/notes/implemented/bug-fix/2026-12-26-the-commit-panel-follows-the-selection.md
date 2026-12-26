# Agent Note: The panel under the commit graph is about the commit chosen now

Status: implemented

## Problem

The panel showed whatever was read last. After choosing another commit it kept the old name and files until the new ones came, and for good when they could not be read: a toast passed by and the graph marked one commit while the panel showed another. The same happened after going to another workspace.

## Decision

- **The panel follows the choice, not the answer.** It names the chosen commit at once, from the row of the graph, and drops the files of the one before.
- **While the files are read it shows that; when they cannot be read it says why and offers Retry**, in the place of the files instead of a toast.
- **A choice belongs to its checkout** and is dropped with it.

## Alternatives considered

- **Keep the old files until the new ones arrive**: it saves a short flicker, but for that time the name or the files are wrong.
- **Remember the choice of each checkout**: the graph would have to load as far back again to show it. Nobody asked for it.

## Consequences

- Going from one commit to the next shows an empty panel for a moment on a slow connection.

## Verification

`CommitFiles` hides a commit from Git, chooses it, and reads it again once it is back.
