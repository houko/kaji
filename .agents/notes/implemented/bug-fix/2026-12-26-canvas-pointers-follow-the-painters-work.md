# Agent Note: A pointer is on the canvas while its painter works, and the clock runs while a pointer moves

Status: implemented

## Problem

A pointer left the shared canvas only when its swarm heard that the painter was done. A painter that got another message after that, or drew in a call that outlived its turn, put up a new pointer that nobody removed, and so did one that was deleted. The board of such a canvas then stepped 20 times a second for good. It also did so whenever all painters waited for their models.

## Decision

- **The state of the painter's session decides.** Every session update of a painter that is not at work takes its pointer off, and so does its deletion. The swarm's own signal stays, but nothing depends on it.
- **A painter whose turn was stopped or failed loses its pointer at once.** One call may hold 4000 points, which take minutes to draw. The board does not count on the canceled call to lift the pen, since the call reaches it through the painter's harness. A painter that is done still gets everything drawn.
- **`canvas_draw` checks once more when it returns**, because it may join a pointer after the last update of its session.
- **The clock parks.** When no pointer has strokes, moves or is about to appear or leave, the board is saved if it changed, and the clock waits on a channel. Everything that gives a pointer something to do writes to that channel under the board's lock, so no wake is lost.
- **The clock ends only after viewers were told of the last pointer.** A picture that could not be saved is tried again every 5 seconds while pointers are there.

## Alternatives considered

- **Remove pointers that were idle for some minutes**: needs no session state. A model may think longer than any such limit, and its pointer would jump back to the bottom of the picture.
- **End the clock instead of parking it**: one state less. Each call of `canvas_draw` would then start it through `Boards`, whose lock is held while a picture is saved.

## Consequences

The time of the frames stands still with the clock. The app already catches up after such a gap.

## Verification

`TestClockStandsStillWhilePaintersThink`, `TestStoppedPainterLeavesItsStrokesUndrawn`, `TestStoppedPointerIsSeenLeaving` and `TestPictureIsSavedOnceTheStoreWorksAgain` cover the board. `TestDemoSwarmPaintsWhileAClientWatches` covers a late call, a later turn and a deleted painter in a running daemon, and `TestBudgetStopsPaintersAndTheirPointers` a swarm that is stopped in the middle of its picture.
