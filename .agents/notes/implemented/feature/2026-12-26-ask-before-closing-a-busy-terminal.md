# Agent Note: Asking before a terminal with a running program closes

Status: implemented

## Problem

Closing a terminal pane ended its shell and everything in it at once. The button stands beside those that split and rename, and the key is near others, so a build or a dev server could go by a slip.

## Decision

- Closing a pane, with its button, its key or its menu, asks first when a program runs in it, and names the program. A shell that waits for a command closes at once, as before.
- The daemon says what runs (`terminal.running.request`), since it may be on another computer. It takes the child of the shell whose process group has the terminal. Jobs in the background and helpers of the prompt do not count.
- A terminal without a shell, or one whose shell was given a command to run, is a running program itself.
- The pane component asks through `workspace.Options.BeforeClose`, which covers every way the user closes a pane or tab but not a terminal that ends by itself.

## Alternatives considered

- `TerminalInfo.CommandRunning`: it comes from the shell integration, which only zsh has, and carries no name. It still counts when no process is found, as for a loop the shell runs by itself.
- Asking always, as the phone does: a waiting shell has nothing to lose, and a question that is nearly always answered with yes is no longer read.
- A switch to turn it off: left out until somebody misses it.

## Consequences

- Closing waits for the daemon's answer, two seconds at most. After that, and with an older daemon, what the terminal last said of itself decides, without a name.
- Windows does not tell which program has the console, so there any program the shell started counts.

## Verification

- `packages/daemon/terminal/running_test.go`: a waiting shell with a job in the background, a command, its end, a terminal without a shell and a shell with a command of its own.
- `TestTerminalActivityRenameInputAndCapture` asks over the wire, and `TestKajiTerminalSplits` keeps and then closes a terminal that runs `cat`.
