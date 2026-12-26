# Agent Note: A page of a history has a size, not only a number of rows

Status: implemented

## Problem

A page of a conversation is one message on the connection, and the daemon closes a connection that has more than 8 MiB waiting. Each row is bounded, to 64 KiB for a tool call and 256 KiB otherwise, but a page counted only rows and was extended to whole turns. A turn with some 130 long tool calls passed 8 MiB, so the daemon closed the connection, the app connected again, asked for the same page and lost the connection again.

A jump to an earlier message asked for one page of at most 980 rows and did nothing when the message was further back or gone.

## Decision

- **The daemon cuts the page** (`rowsInPage`, `packages/daemon/session/timeline_sync.go`) at `TimelinePageBudget`, 2 MiB of JSON. This also protects older apps. A page has at least one row.
- **It cuts at the far end, and says that there is more**: a tail or older page drops its oldest rows and sets `hasOlder`, a forward page drops its newest and sets `hasNewer` and `hasMore`. The next page starts at the row next to the last one received, so no row is skipped. The cut may be in the middle of a turn, also when whole turns were asked for.
- **Pages wait for the connection** (`sendHistoryPage`): several chats that read at once would together pass 8 MiB.
- **A jump reads page after page** until it has the message, and says that the message is no longer in the conversation when it is not there.

## Older apps and older daemons

- **Old app, new daemon**: it follows `hasOlder`, `hasNewer` and `hasMore` with the sequence of the row at the edge, so it reads every row. A very long turn first shows from its middle, without its prompt, until the reader scrolls up. A jump to a message that is more than one page back does nothing, as before for more than 980 rows; jumping again gets further each time.
- **New app, old daemon**: the app sends the same requests and gets whole turns. A page of more than 8 MiB still ends the connection until that daemon is updated. Jumps already go on over several pages.

## Alternatives considered

- **A limit in the request**: the app could choose it for a slow connection. Older apps would not send it and stay broken.
- **Cut only between turns**: no turn would start in its middle. One turn alone can be too large, and dropping the rest of a turn can leave a first page of one or two rows.
- **Raise the outbound limit**: it moves the limit to longer turns, and a phone on a slow connection would wait for all of it before it shows anything.

## Consequences

- Each page is encoded once more to measure it, at most 2 MiB.
- A page of a long turn holds fewer rows than asked for. Callers must follow `hasMore`, `hasNewer` or `hasOlder` and not compare the number of rows with their limit.

## Verification

`TestHistoryPagesStayWithinTheirBudget` reads one turn of 150 long tool calls in all directions and checks the size of each page and that every row comes once. `TestLongHistoriesKeepTheConnection` reads such a turn twelve times at once over one connection. `TestJumpReadsBackToTheMessage` covers jumps over several pages and to messages that are gone.
