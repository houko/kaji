# Agent Note: The message box opens into a page

Status: implemented

## Problem

The message box grows with its text to ten lines. A long task description, with a list and a piece of a log, was written through that slit, and Return sent it unless the person remembered Shift.

## Decision

- **A button beside Send opens the box to most of the window** (`LargeEditor`), in a session, in the split and on Home. It is the same editor, so the draft, the attachments, the suggestions and what an input method composes stay as they are.
- **Return starts a line in the large box**, also where it sends otherwise. The key that sends stays the one the user has.
- **Escape makes it small again**, before the box's other keys and after an open list of suggestions.
- **Sending makes it small**, so that the answer has its room. The draft tells: one that goes away without the user's typing was sent, whichever key or menu did it. A user who deletes the text to start over keeps the large box.
- **Another session starts with the small box.**

## Alternatives considered

- **A dialog with an editor of its own**: it would need every suggestion, attachment and shortcut of the box a second time, and cut off a composition on the way there.
- **Remember that it was open**: it covers the conversation, which is what one opens a session for.

## Consequences

- The side chat, the small quick task window and phones keep their boxes. A phone's box already grows with the room above the keyboard.
- The height comes from `chat.Composer`'s `EditorHeight` (nsgo-dev/nsgo#6268). It is 60% of the window at most, and in a workspace no more than the column leaves beside the tabs, some of the conversation and whatever else stands in the dock, which is measured, so the buttons under the editor stay in view.

## Verification

`TestLargeEditor` opens and closes the box in each of these ways. `TestKajiLargeComposer` writes and sends a long message in a session and on Home.
