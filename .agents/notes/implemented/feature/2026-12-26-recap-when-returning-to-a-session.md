# Agent Note: A recap when the user comes back to a quiet session

Status: implemented

## Problem

Someone who runs several sessions opens one after a while and has to read up on what it did and whether it waits for them. Kaji showed only the last message, which often is a long report or a short question without its context.

## Decision

- **The daemon writes the recap when it learns that the user came back.** Clients already report which session is on screen and when their user was last active. A session that newly comes on screen, or is on screen when the app or the user returns, counts; one that stays on screen while its user reads does not. This needs no request of its own and works for every client.
- **Only for a session at rest**: quiet for five minutes, no turn, no open question or permission, nothing queued, not waiting for other sessions, and with more than one question and its answer to sum up.
- **Once for each end of the conversation.** A recap that could not be written is not tried again until the session goes on or the daemon restarts, so opening a session repeatedly costs nothing.
- **It is part of the session and not of its timeline**, with the position it covers. No agent sees it, and `CurrentRecap` hides it as soon as the session goes on, on every client alike.
- **It is written on the metadata generation models**, like titles, from at most the last 160 rows cut to about 3000 tokens, with the same treatment of the conversation as mere source material.
- **It begins with what the user asked for in the first place.** Someone back after hours, with several sessions open, may not know any more what this one was for, and the end of the conversation does not say. The same request to the model therefore gets the beginning too: the first three prompts and the replies to them, at most 4000 bytes, because a first message can be a picture alone. A beginning that names nothing leaves the line out.
- **It is on by default and has a switch** beside the other metadata settings. One small request for a return after a break is in the order of a title.

## Alternatives considered

- **A request sent by the app when a session is opened**: every client would need the rules for when it is due, and the phone and the command line would each get them later.
- **Writing it when a turn ends**: ready at once, but it costs a request for every turn, most of which the user watches.
- **A row in the timeline**: it would take part in search, forks, handoffs and counting, and would read as something the agent said.
- **The title as the word on what the session is for**: titles that follow the conversation name what it is about now, and a title is too short to name the problem.
- **The first prompt as it was written instead of a summary**: it can be a page long, a picture, or "look at this".
- **Showing the last assistant message instead**: free, but it is what the user already had.

## Consequences

- The recap appears a few seconds after the session is opened.
- The end of the conversation goes to the model that metadata generation uses, which can be another provider than the session's, as its first prompt already does for the title.
- A recap changes the session's `UpdatedAt`, as marking it read does.
- Every recap costs up to 1000 tokens more for the beginning.
- A recap written before this has no such line until the session goes on.

## Verification

`TestConversationOpening` covers what counts as the beginning. `TestRecapOfAQuietSession` and `TestRecapIsLeftOut` cover when a recap is written, that it stays out of the timeline, and that a session that goes on meanwhile drops it. `TestReturnedTo` and `TestComingBackToASessionWritesItsRecap` cover the return of the user and the switch, and `TestKajiSessionRecap` the line in the app and its setting.
