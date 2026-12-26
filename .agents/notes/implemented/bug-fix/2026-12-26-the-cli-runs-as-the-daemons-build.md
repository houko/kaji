# Agent Note: The installed CLI runs its commands in the daemon's build

Status: implemented

## Problem

Auto-update and `kaji rollout` put a new build into `<home>/daemon-builds` and switch the daemon to it. The `kaji` file on PATH stayed what it was when it was installed: a user had CLI 0.2.0.128 with daemon 0.2.0.164. The old CLI lacks the new commands, can fall behind the protocol the daemon speaks, and `kaji daemon status` showed two versions without saying what to do.

## Decision

A `kaji` binary that is an older release than the build its daemon was updated to hands the whole command line to that build. `ForwardToDaemonBuild` in `apps/cli/internal/daemoncmd/forward.go` does it at the start of `main`, before the command line is parsed, so commands and flags that only the newer build knows work too. On Unix it is an `exec`; on Windows the build runs as a child and its exit code is passed on.

- **Which build**: the rule is `newerSelection`, which a service also uses to start the installed update. Only a release forwards, and only to a newer build of an official release or a rollout. A development build and a build pinned with `kaji daemon swap` never take part.
- **The running daemon decides**: its PID record must have the hash of the selected build. While a daemon has not switched yet, or after an older one was put back, the CLI stays itself. The matching record also stands in for hashing the file, which would cost time on every command. Without a daemon the file is hashed and its protocol checked, as when a daemon starts, and it has to print its version within five seconds, because nothing shows yet that it runs here.
- **Whose file**: on Unix the selection and the binary must belong to the user or root. Otherwise `--home` with the folder of someone else would run a program they chose.
- **Never forwarded**: `kaji` without a command, [which shows its welcome at once](2026-12-26-bare-kaji-never-waits.md); `daemon run`, the workers and shims (commands that start with `_`) and `rollout apply`, because they are the binary they were started as; and `daemon service`, because a service file must not name a build that `PruneVersions` removes later.
- **`KAJI_NO_FORWARD=1`** runs the called binary itself. The binary removes it from its environment, so daemons and sessions do not inherit it. SSH host setup sets it where it asks a binary for its version or starts the version it just installed, and `kaji ui` where it reads the build of an app bundle. The name is a contract with the CLIs on other hosts and must stay.
- **`kaji daemon status`** shows one `Version:` when both agree. Otherwise one line has both and the command that makes them one. The JSON output is unchanged.

A command in `~/.local/bin` is also [linked to the daemon's build](2026-12-26-the-kaji-command-is-a-link-to-the-daemons-build.md), which covers development builds and other homes. Forwarding is for a `kaji` anywhere else.

## Alternatives considered

- **Replace the installed file when the daemon is updated**: it would also heal CLIs that were installed before this change. The file may belong to root, Homebrew, an app bundle whose signature it would break, or be a link that SSH setup manages; there may be several; and a rollback would have to put each back. The daemon does not know which file the user calls.
- **Point a link on PATH at the current build**: a file that is there today is no link, so every installation would have to change, with the same ownership problem.
- **Only explain the difference in `daemon status`**: the old CLI would still lack the commands of the new version.

## Consequences

- One CLI file has to be installed only once. It follows updates, rollouts and rollbacks by itself.
- A CLI from before this change cannot forward and has to be replaced once by hand.
- For every command, a release CLI reads a small JSON file, and when an update is selected also the daemon's PID record. When no daemon runs it reads the whole selected binary once and runs its `version` command.
- With `--host`, the CLI still follows the daemon of this computer, so its version can differ from that of the other host. `daemon status` says so.
- `--app` is not looked at before forwarding: the build is that of the default home.

## Verification

`forward_test.go` in `apps/cli/internal/daemoncmd` covers which builds and command lines are forwarded, and runs an old CLI as a process that becomes the selected build. `TestStatusNamesOneVersionUnlessBuildsDiffer` checks the status lines. `TestBootstrapUpdatesADaemonWithDetachedTurns` in `packages/sshtunnel` uses a remote CLI that would forward. The Windows variant is only compiled.
