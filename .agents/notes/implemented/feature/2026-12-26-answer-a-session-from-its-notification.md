# Agent Note: Answering a session from its notification

Status: implemented

## Problem

A notification took only Allow once and Deny. To give a finished session its next task, or to answer its question, the user had to open Kaji and find the session, though the daemon already told clients that such a notification can take a reply.

## Decision

- The notification of a finished session has a reply field where the platform shows one. The text goes to the session as its next message.
- The notification of a single question shows the question's options as buttons and takes an answer in the user's own words, unless the question accepts only its options (`NotificationAction.OptionsOnly`).
- A platform shows only so many buttons. Options that do not all fit are left out together, since the user could not tell that some are missing.
- The action's ID carries the window, the host and the question, as the choice may be what starts Kaji again. The window that showed the notification answers; the main window answers for one that is gone.
- Messages go through the outbox, so they wait for a host that is not connected yet and come back to the composer when the session refuses them. Text typed for a question that was answered meanwhile reaches the session as a message.

## Alternatives considered

- Remembering the actions of shown notifications in memory, as for permissions: text typed after a restart would be lost.
- A plain Reply button where no field shows, which opens the session: pressing the notification does that already.

## Consequences

- Finished sessions still notify only after the user opts in.
- Remote pushes carry the kind of action, but Kaji's own phone app registers for none, so on phones this covers the notifications the app shows itself.

## Verification

- `TestKajiNotificationReplies` answers a question with an option and in words, and sends a finished session its next message.
- `notification_reply_test.go` covers what counts as an answer and which window takes it.
