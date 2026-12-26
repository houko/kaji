# Agent Note: What a program asks its terminal gets one answer

Status: implemented

## Problem

Programs ask their terminal things, such as where the cursor is or what it can do, and read the answer as input. Every app that shows a terminal of Kaji emulates it and answered. With two apps on one terminal the program got two answers and took the second for keys. With no app nothing answered, since the daemon's own emulator dropped what it would say, and the program waited or went on without the feature.

## Decision

- **The daemon notes what the program asks** (`terminal/answers.go`), before any app sees the output: device attributes, status, cursor, modes, sizes, colors, keyboard mode, version, settings and capabilities. A question knows which attached apps owe an answer.
- **The first app's answer counts.** The same answer from another app that owes one is dropped. Input is looked at only if it is nothing but complete answers. An app sends those apart from what is typed or pasted, so everything else passes as it came, and so does an answer that nobody asked for.
- **The daemon's emulator answers when no app does**: at once with none attached or when the last one leaves, and after a second when the attached ones say nothing. An app that closed a terminal stays attached until its connection ends.
- **An answer belongs to an app, not to one of its subscriptions.** An app that attaches again, or that the daemon attaches again because it fell behind the output, still owes what it owed.
- **Input never waits for the program** (`terminal/input.go`). The daemon answers while it holds the terminal, and a program that reads nothing would otherwise hold up its own output and its closing.
- **The daemon never answers for colors and sizes in pixels**, as its emulator has no theme and no window. Without an app these questions stay open, as before.
- **Shift+F3 has the bytes of a cursor in the first row** (`ESC [ 1 ; 2 R`). It is dropped only where an answer is due and the daemon's emulator has the cursor on that very cell.
- **Everything is bounded**: 32 questions at a time, each for five seconds.

All of it is in the daemon, so apps from before this change get it as well.

## Alternatives considered

- **Only the daemon answers**: one source, but it does not know the colors, and older apps would go on answering.
- **One app is chosen to answer**: it may be the one whose terminal is closed or whose connection hangs.
- **Drop repeated reports by their form alone**: Shift+F3 would be lost, and so would a report that a mode asks for.

## Consequences

- An answer that takes longer than a second over a slow connection loses against the daemon's. Both emulators are the same library and follow the same output, so the answer is the same.
- Shift+F3 is lost in one case: another app has answered a question, this one still owes its answer, and the cursor is on the cell that the key looks like.
- Answers to pictures sent with the kitty protocol still arrive once for each app.

## Verification

`answers_test.go` runs a program in a real terminal with none, one and two NSGo terminals attached, with one that says nothing, and with questions about colors. The rest of it tests each kind of question, typed and pasted text, Shift+F3, late answers and the bounds. `TestTerminalQueryOfTwoAppsGetsOneAnswer` does the same over two connections to a daemon. Before the change the program got no answer without an app and two with two.
