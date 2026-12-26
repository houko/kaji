# Agent Note: The comments of the Review tab give way to the diff

Status: implemented

## Problem

In a pane too narrow for the comments beside the diff, they stood under it and always took 40% of the height. In a window of 1280x795 that left six lines of the diff, and the comments' own part was so low that "No comments" was cut off between its header and the button that had nothing to send.

## Decision

- **Without comments the part under the diff is its header line.** It already says "0 comments" and holds the filters, so the empty list and the disabled buttons are left out.
- **With comments, a pane that would leave the diff less than 200 points folds them to that line**, and the count becomes the button that unfolds and folds them. In a higher pane they stay open as before. What the user chose holds until the app closes.
- **What asks for the comments opens them**: the pull request's "unresolved threads" line and each filter.
- **The buttons that send stay while there is something to send**, also folded, so a written note is sent without unfolding first.

Beside the diff nothing changes.

## Alternatives considered

- **Shrink the list**: with the header and the buttons at their height, no row would fit into what is left.
- **Fold the toolbar or the message box instead**: they belong to every file of the diff and to the whole workspace.

## Consequences

- A comment of the pull request that arrives in a short window shows only as a higher count until the comments are unfolded.

## Verification

`TestKajiDurableDiffNotesVisualAcceptance` measures the diff and the part under it without and with comments, unfolds and folds them. `TestKajiReviewThreadsMovedToReview` opens them from the pull request.
