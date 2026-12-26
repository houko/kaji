# Agent Note: An edited queued message goes ahead of the draft

Status: implemented

## Problem

Editing a queued message withdraws it from the daemon and gives it back for editing. With a draft in the composer it was put aside under a line that could be used only once the composer was empty, so pressing Edit seemed to do nothing.

## Decision

`ChatUXState.editQueued` puts the message ahead of the draft with `RestoreDraft`, attachments included, and names the pane in `QueueJoined`. That composer takes the focus with the caret at the end. The main view, the split and the phone share this through `focusJoinedDraft`.

- **Off screen**: when the user went to another conversation before the daemon answered, the message is put aside as before, and the draft on screen is not touched.
- **Remove**: a message that was removed, not edited, is still only offered for recovery.
- **Dictation**: a recording into that draft ends, because it would write over the joined text.

## Alternatives considered

- **Put the message behind the draft**: the caret would stay with the text being typed. The queued message was written first and usually comes first in the conversation, and a send that failed is already put ahead of the draft.

## Consequences

- Edit always shows the message at once, and nothing that was typed is lost.
- The two texts become one message. Someone who wanted to send them apart has to cut one out.

## Verification

`TestEditedQueuedMessageJoinsTheDraft` covers the cases above, `TestPhoneEditedMessageJoinsTheDraft` the phone, and the scenario `TestKajiQueueEditJoinsDraft` the main view and the split.
