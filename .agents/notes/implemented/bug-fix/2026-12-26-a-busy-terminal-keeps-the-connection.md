# Agent Note: A busy terminal keeps the connection

Status: implemented

## Problem

A computer and a client share one connection for chat, Git, files and all terminals. The daemon put every read of a terminal straight into the connection's send queue, which holds 256 messages and 8 MiB and closes the connection when it is full. A command that prints a lot over a slow link therefore disconnected the whole computer. The client had the opposite fault: a terminal that read too slowly lost output after 256 pieces without a word, and went on with a wrong screen.

## Decision

- **Each attachment has a queue of its own** (`terminalStream` in `packages/daemon/server/terminal_stream.go`). It hands output to the connection only while less than 256 KiB of terminal output and 64 messages wait there, and joins what piles up into frames of up to 64 KiB. The loop that reads the terminal never waits for a client.
- **Terminal output is counted apart from the rest** (`termBytes`). A file transfer keeps 4 MiB waiting for as long as it runs, and a terminal that waited for the whole queue to empty would stand still until the file is there.
- **Output is dropped, never the connection.** When more than 4 MiB (`protocol.TerminalSoftBackpressureBytes`) wait for a client, the daemon drops them. Once the client has room again, it subscribes anew and sends a terminal reset (`ESC c`) and a snapshot.
- **The reset must come before the snapshot.** A snapshot starts from a fresh terminal: it clears the screen, but it does not take back modes, and the client may have stopped in the middle of a sequence.
- **A snapshot always goes out whole**, whatever is dropped behind it. Otherwise a terminal that never pauses would never show a complete screen.
- **The reply to `terminal.attach` comes before any output of the attachment**, and the output of the attachment it replaces ends before the reply. The client relies on it: `TerminalConn` takes its slot on the read loop with the reply, and everything before the reply is old.
- **A computer reached through another one is slowed down on the way.** The computer in between stops reading from it while the client has 4 MiB or 64 messages to take, so the output piles up where the terminal runs and is dropped there.
- **The system holds at most 512 KiB of a connection's output** (`socketSendBytes`). By itself it holds several megabytes and lets the next write go on only once a good part of them is gone. On a slow connection that took longer than the 15 seconds after which the daemon takes a client for dead, so a busy terminal ended the connection all the same.
- **The client does the same for a reader that is more than 16 MiB behind**: it drops the output and attaches again when the reader comes back.

The wire format is unchanged. An older client sees fewer and larger frames, and an ordinary reset in the output.

## Alternatives considered

- **Slow the program down**, as a local terminal does: nothing is lost. The program would then run at the speed of the slowest phone that looks at it, and stop while that phone sleeps.
- **A connection for each terminal**: the queues are separate for free. Every way to reach a computer (relay, SSH, routes through another computer) would have to carry several connections, with their own sign-in.
- **Enlarge the queue**: a longer flood ends the connection all the same, and chat waits behind more output.

## Consequences

- A single connection to a far computer carries at most about 512 KiB for each round trip.
- A client that fell behind lacks the output in between if it is no longer in the daemon's scrollback of 2 MiB.
- A snapshot holds the terminal's lock. It waits up to a second for a program that is in the middle of a synchronized update, and the program's output waits with it.
- A terminal without an emulator falls back to its raw scrollback, which may begin in the middle of a line.

## Verification

`TestBusyTerminalKeepsTheConnection` prints 40 MB over a slow link, runs a conversation meanwhile and compares the last screen. `TestBusyTerminalOnARouteKeepsTheConnection` does it through another computer. `TestTerminalStreamOrder` covers the reply, the reset, attaching again and closing. `TestTerminalSlowToReadGetsItsScreenAgain` covers the client.
