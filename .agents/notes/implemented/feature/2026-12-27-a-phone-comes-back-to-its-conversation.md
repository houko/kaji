# Agent Note: A phone comes back to its conversation

Status: implemented

## Problem

A phone ends apps in the background when it wants their memory. Someone who read a conversation, answered a call and came back found the first page of Kaji and had to look for the conversation again.

## Decision

- As the app goes to the background with a conversation on top, it keeps the computer, the session and the time. In front it keeps none.
- A start within an hour leads back to that conversation, once the computer knows the session, with the way back to the first page.
- A link, a pressed notification, something shared into the app, another tab or another page comes first, and so does an answer of the computer that takes longer than five seconds: a page that changes under the user's hand is worse than one press more.

## Alternatives considered

- Coming back after any time, or after a day: hours later Control, which shows what waits for the user, is the better start.
- Keeping the whole stack of pages: the files, changes and terminals over a conversation need the workspace loaded first, and one press leads to them.
- Keeping the place while the app is in front: a page that breaks the app would be opened again at each start.

## Consequences

- Closing the app by hand looks the same to the app as the system ending it, so it leads back too.
- Desktops keep their own window and page and are not concerned.

## Verification

- `TestKajiMobileComesBack` leaves a conversation, starts again on it, and starts on the first page two hours later.
