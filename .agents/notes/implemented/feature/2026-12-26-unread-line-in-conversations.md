# Agent Note: A conversation marks where its unread part begins

Status: implemented

## Problem

A session works on while the user looks at another one. The sidebar says that it has something new, and that clears as the session comes on screen. The conversation opens at its end, and nothing in it says how much of what stands above was already read, so the user scrolls up and compares with what they remember.

## Decision

A conversation that opens with new rows shows a line, "New", above the first of them.

- **How far it was read** is the sequence of a row per host and session (`state.ReadMarks`, stored on the device as `kaji.readMarks`). It moves while the conversation is on screen and rests at its end. A reader who scrolled up keeps the mark at the last row that was there before.
- **Where the line goes** is `chatview.UnreadEntry`, over the entries the chat shows. It needs an entry that has only unread rows: a folded turn or a group of tool calls that also stands for read rows is passed over. A message of the user's own is passed over as well, so a prompt sent from another device stands above the line and its answer below.
- **When it moves**: only as a conversation opens (`readingPlace.follow`). The last row it had then is kept, and later rows never get the line, as they arrive in front of the reader. Another pane or another part of the app in between leaves the line alone unless something arrived meanwhile, since the app keeps the last visit of the main chat and of the split (`ReadMarks.Open`) and not the view, which goes with the page. Opening another session in between ends the visit.
- **Without a line**: a conversation opened for the first time on the device, and one whose read part is not loaded yet. In the second case the line comes with the page of older history that holds it.

A rewind needs no care, as the daemon never uses a sequence twice.

The line is a part of the entry it stands above and not an entry of its own, so the projection, the scroll anchor and the prompt outline work as before. The conversation still opens at its end.

## Alternatives considered

- **The time of the attention that clears**: the daemon already sends it, and every device would agree on it. It is set when a turn ends and not when the user stops reading, and a session that still runs has none.
- **A mark on the daemon, shared by all devices**: reading on the phone would move the line on the desktop. It needs a message for every row read, and two devices at different places in one conversation would pull at the same mark.
- **Open the conversation at the line**: the user would start where they stopped. Today a session opens at its latest answer, which is what most visits are for, and a long absence would open far above it.

## Consequences

- A window in the background still counts as reading if the session is on screen and at its end, so what arrives while the user works in another app gets no line.
- Reading on one device does not move the line on another.
- The phone has a conversation view of its own and neither shows the line nor moves the mark.
- Marks go when a session is archived or deleted. One of a session deleted while the app was closed stays, at a few dozen bytes.

## Verification

`TestUnreadEntry` covers the place of the line among folded turns and groups, `TestReadMarksOutliveTheApp` the storage, and `TestUnreadLine…` in `ui/workspace` the visits, the user's own messages, the end of the transcript, the anchor as older history loads, and a rewind. `TestKajiUnreadLine` runs the app against a daemon whose session works while another one is on screen.
