# Agent Note: Bare kaji never waits, and an earlier config is migrated

Status: implemented

## Problem

A user typed `kaji` on a Mac and it hung without a word. Bare `kaji` opens no TUI, looks for no daemon and takes no lock; it prints its help. Before that, [it hands the command line to the build its daemon was updated to](2026-12-26-the-cli-runs-as-the-daemons-build.md). That hand-over is an `exec`: when the new program does not get to run, nothing is left that could give up. A selected build that sleeps reproduces it, with and without a terminal. What held the build on the user's Mac is not known, because that computer could not be examined.

Two more waits and refusals were found with it. Commands that follow events, such as `kaji mirror`, connected without any time limit, so a port that accepts and never answers held them forever. And a `config.yaml` with the setting names from before sessions were called sessions was refused by every command that read it, even one that only needed the address.

## Decision

- **Bare `kaji`**, also with `--home`, shows a welcome drawn by the binary that was called and never forwards: the version, the state of the daemon, how many hosts are online, how many sessions run, which host gets the next work, and four commands. `kaji --help` still forwards and lists all commands of the newer build.
- **The welcome has a budget** of 1.5 seconds (`collect` in `apps/cli/internal/welcome`). Everything that reads the home or the network runs beside it and is left behind when the time is up; what was learned until then is shown. It must never create a home or start a daemon. Without a daemon it shows how to start one.
- **It never asks the terminal anything**, such as its background color, because one that does not answer is a wait too. Its colors come from the app icon and can be read on dark and light. Output that is no terminal is plain ASCII text without colors, `NO_COLOR` is followed, and `--json` prints the data.
- **A build that no daemon runs** has to print its version within five seconds (`starts` in `apps/cli/internal/daemoncmd/forward.go`) before a command is handed to it. Otherwise the command runs in the called binary, with a warning. A build that the daemon runs has shown that it starts.
- **`cmdutil.DialClient`** gives every connection at most `RequestTimeout`, whatever context the command passes. The limit covers only connecting, not what the command does afterwards. A timeout and a refused connection are told in plain words; the cause stays available to `errors.Is`.
- **Old setting names** (`renamedKeys` in `packages/daemon/config/config.go`) are read as the present ones. Where both exist, the present one wins. Opening the config must not write the file: only the daemon does, with `SaveMigrated`, after it could open the database. A home from that time usually also has a database this version refuses, and its user has to go back; the earlier version would ignore the present names and lose its cost limits. A setting that the user edits is saved with the present names at once.
- **`store.CheckReadable`** is asked before the app, `kaji daemon swap` or the service stops a running daemon to replace it. The refused config used to stop them on a home whose database is too old.
- **The app's "Install CLI"** puts `~/.local/bin` on the PATH in `.zshenv` instead of `.zshrc`, which zsh does not read for scripts and commands over SSH.

## Alternatives considered

- **Run every forwarded command as a child with a time limit**: it would also cover a build that the daemon runs. The child would no longer own the terminal, signals and exit code as the `exec` gives them, and a command that works for long cannot be told from one that hangs.
- **Print only the help for bare `kaji`**: it needs neither the home nor the network and cannot wait. It is a wall of sixty commands and does not say whether Kaji works, so the welcome replaced it, with the budget.
- **Draw with Lip Gloss**: the usual library for this. Version 2 runs `tmux info` without a time limit when a program that imports it starts inside tmux, so every `kaji` command could hang. `charmbracelet/x/ansi`, which the workspace already had, has the styles and widths that are needed.
- **Write the migrated config when it is opened**: simpler, but any `kaji` command would then change a home whose user still has to go back to the earlier version.

## Consequences

- With an older installed CLI, the welcome is that of the older CLI. It names the version of the daemon when that is another one.
- Scripts that read the help from bare `kaji` have to call `kaji --help`.
- While no daemon runs and an update is selected, each command starts that build once more.
- If a build stops starting while its daemon still runs, commands other than bare `kaji` wait for it.
- A `PATH` line that is already in `.zshrc` is not moved. Such a Mac needs the line in `.zshenv` by hand.

## Verification

`TestABuildThatHangsDoesNotHangTheCLI` runs an old CLI beside a selected build that sleeps, `TestADaemonThatDoesNotAnswerIsGivenUp` connects to a port that never answers, and `TestConfigOfAnEarlierVersionIsMigrated` covers the names and when they are written. `apps/cli/internal/welcome` tests the budget with a call that never returns, the daemon's states and output without a terminal. How it looks was checked by eye in pictures of its output, in dark and light, with 256 and 16 colors, without colors and 44 columns wide. Nothing was run on macOS.
