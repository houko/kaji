# Agent Note: A message can wait for a chosen time

Status: implemented

## Problem

Some messages belong to a later moment: check a nightly build in the morning, continue once a teammate has pushed, start long work at night. Automations can do that, but they are made for repeated work, live on another page and start from a prompt written there. A user who already has the message in the composer had to keep it somewhere and come back.

## Decision

Send's menu offers "Send later" with the times that Snooze offers and a custom one. The daemon keeps the message in the session (`SessionSnapshot.LaterMessages`) and sends it when its time comes, exactly as if the user pressed Send at that moment. The composer's tray lists what waits. A message can be edited, sent now or withdrawn there and with `kaji session later`.

- **A phone has the same**: holding Send offers the times, and what waits stands at the end of the conversation as the queue does, with its time or the reason it was not sent. A tap opens what can be done about it.
- **The host keeps it, not the app**: it goes out with the app closed or the laptop away, and every connected client sees the same list.
- **It is not the queue**: the queue holds the work a session does next, and it makes the session read as busy. A message for tomorrow does neither. When its time comes during a turn, it joins the queue like any other message.
- **A failure waits for the user**: the message stays in the list with the reason and is not tried again by itself, as a message sent hours after its time can do harm.
- **It is sent once**: the message's own ID is its client message ID, so a daemon that stops between sending and saving does not send it twice.
- **The clock is looked at every 30 seconds**: a timer stands still while a machine sleeps. What came due while the daemon was down or the machine slept goes out shortly after.

## Alternatives considered

- **An automation with one run**: it would show on the automations page, needs a name and a schedule, and does not take the attachments or the place of a message in its session.
- **A time on a queued message**: everything that reads the queue would have to learn that some entries do not count yet.
- **A timer in the app**: nothing would be sent once the app is closed.

## Consequences

- A session with waiting messages stays loaded in the daemon and cannot move to another host until they are sent or withdrawn. An archived session keeps them and sends none until it is restored.
- A new session's composer does not offer it, because there is no session yet that could keep the message.
- At most 20 messages wait in a session, and at most a year.

## Verification

`packages/daemon/session` tests sending at the chosen time, now, after a restart and after unarchiving, and the reason kept when a message cannot be sent. `TestCLISessionLater` covers the command, and `TestKajiSendLater` the menu, the custom time, the tray, editing, withdrawing with a way back and sending now. `TestPhoneSendsAMessageLater` does the same on a phone.
