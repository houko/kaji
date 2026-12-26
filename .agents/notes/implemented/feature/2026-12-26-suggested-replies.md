# Agent Note: Suggested replies

Status: implemented

## Problem

A turn often ends with a question or an offer whose answer is a few words: yes, the second option, run the tests, open the pull request. The quick replies are the same after every turn, so they fit few of them.

## Decision

- **The metadata model writes up to three replies to the turn on screen**, from the end of the reply and the message it answers, in the language of the user. An empty list is a good answer and shows nothing.
- **It is off until the user switches it on** in Settings > Models, whose text says that each turn costs a request. The host keeps the switch and refuses the request while it is off.
- **The app asks for the session on screen once its turn is over**, so sessions that work in the background cost nothing. The daemon asks the model once for each turn, however many devices show it and also when the model fails. It keeps the answer in memory only.
- **A reply goes into the message box and never further.** On a computer they stand over the empty box, and Tab takes the first one; on a phone they come before the quick replies. They go as soon as the box holds something, and come back when it is emptied.
- **No replies while something else asks**: a permission, a question or a queued message; none for a turn older than twelve hours, for side chats or for the demo agent.

## Alternatives considered

- **Write them with the turn into the session's record**, like a recap: every turn of every session would cost a request, seen or not.
- **The first one as the placeholder of the box**: it reads like a text that is there already, and hides the hint of what the box is for.
- **Send on a press**: one wrong press would start work.

## Consequences

- An older app that saves the host's settings switches it off, as it does with the other switches of that group.
- The second chat of a split view has no suggestions.
