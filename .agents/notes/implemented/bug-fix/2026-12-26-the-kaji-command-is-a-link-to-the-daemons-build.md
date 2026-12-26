# Agent Note: The kaji command is a link to the daemon's build

Status: implemented

## Problem

After a rollout, `~/.local/bin/kaji` went on naming the build it was once linked to, while the daemon ran a newer one. [Running commands in the daemon's build](2026-12-26-the-cli-runs-as-the-daemons-build.md) did not cover it: only a release hands its commands over, and only for the home it finds by itself. A link to a development build of an earlier rollout never does, nor does a shell without the `KAJI_HOME` of the daemon. The build behind such a link was also removed after a day, which left no command at all. `kaji --version` did not exist.

## Decision

A daemon that takes over a home points `~/.local/bin/kaji` at the binary it runs. `followDaemon` in `apps/cli/internal/daemoncmd/clilink.go` does it in `RunDaemonMember`. Rollouts, updates, `kaji daemon swap`, rollbacks and restarts all start a daemon there, so they need nothing of their own, and a stale link heals at the next start. It must stay in the daemon: the load balancer, which outlives updates, may be of a version that does not know it.

- **Which daemon**: the one that runs as the user service, the one of the default home, or the one in whose `daemon-builds` the link already points. Others, such as trial daemons, never touch it. Neither does a test binary, which its build info gives away.
- **What is replaced**: a link or a file that is a kaji CLI, by the main package in its Go build info, which is read without running it; and a dangling link to a file named `kaji` or `kaji-cli`. Everything else stays, and the log says so. A command that is not there is not created. The new link is renamed into place.
- **`kaji daemon link-cli`** does the same on request, and also creates the command.
- **One line**: `kaji daemon status` and `kaji --version` name one version. When the daemon has another one, a single line has both and the command that makes them one. `kaji --version` writes that line to standard error.
- **Cleanup** (`PruneVersions`) keeps the build that the link names.
- **Signatures**: `BuildPlatforms` signs the Mac builds ad hoc when it runs on a Mac. Go signs only arm64 builds, and an unsigned amd64 one was reported killed with exit code 137. This must happen before the hash is taken: the PID record, the delivery over SSH and the forwarding all recognize a build by its hash, so a host must never sign it again.

## Alternatives considered

- **Let development builds forward too**: it needs no link. A developer could then no longer run a build of their own, and a shell without the right `KAJI_HOME` would still not find the daemon's build.
- **Refresh the link in `kaji rollout apply`**: it runs on every host of a rollout. Updates from a release, swaps, rollbacks and restarts do not pass through it.
- **Sign on each host when the link is refreshed**: it would also cover builds made on Linux. The file is the one the daemon runs, and its hash would change.

## Consequences

- The version of the command equals that of the daemon after each roll. Commands started before keep running from their file.
- Forwarding stays for a `kaji` that is elsewhere, such as in a folder of root or in an app bundle.
- A `kaji` in `~/.local/bin` that the desktop app linked to its own CLI is replaced as well when the daemon is a service. Settings then offers to install it again, which lasts until the next start of the daemon.
- A build of one's own in `~/.local/bin/kaji` does not survive a daemon start. It has to be called by its path.
- A daemon that goes back to a version from before this change leaves the link at the newer build.
- Builds made on Linux carry no signature for amd64 Macs.
- Windows keeps the forwarding only.

## Verification

`clilink_test.go` covers what is replaced, which daemon may do it and the version line. `TestPruneVersionsKeepsWhatIsNeeded` has a build that only the link needs. `TestSourceFollowsAndBuildsABranch` checks the signatures on a Mac. The kill with exit code 137 did not reproduce on macOS 26.7 on an Intel Mac, where unsigned, ad hoc signed and overwritten builds all ran.
