# Agent Note: A review note being written waits for its author

Status: implemented

## Problem

The note being written in the Review pane was a signal of the pane. Going to the chat to look something up, or to another workspace, threw the text away without a word.

## Decision

- **The draft lives in `DiffReviewState`**, one for each host and checkout, and stays until it is saved or cancelled. It is a `protocol.ReviewNote` without an ID, whose body is what was typed.
- **It remembers the text of its lines from when it was started.** If the file changes meanwhile, the saved note finds its lines the way every other note does.
- **The field takes the keyboard only when the user starts a note.** A draft that comes back with its workspace must not take the keyboard away from the sidebar.
- **It is kept in memory only.**

## Alternatives considered

- **Keep the draft on disk**: a note is a sentence or two, and one that comes back days later belongs to a change nobody remembers.
- **Save the draft as a note of the workspace**: other clients, and the session the notes are sent to, would see half a sentence.

## Consequences

- Picking other lines while a note is open moves what was typed to them, as before.
- While a checkout has no changes to show, its draft is not on screen. It comes back with the first change.
- The phone has its own page for a note and is unchanged.

## Verification

`DurableDiffNotesVisualAcceptance` leaves an unsaved note for the chat and for another workspace, and saves it after coming back.
