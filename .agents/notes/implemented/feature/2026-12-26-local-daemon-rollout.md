# Agent Note: `kaji rollout` brings merges to all daemons without CI

Status: implemented

## Problem

Without a rollout, a merge reaches standalone daemons only as a signed release: `release-on-main.yml` tags it, `backend-release.yml` builds, signs and publishes it, and each daemon finds it within 15 minutes. Somebody has to start that release ([2026-12-26-releases-start-by-hand](../process/2026-12-26-releases-start-by-hand.md)). When CI is slow, out of minutes or broken, no daemon moves. `kaji daemon upgrade` builds locally, but for one computer, by hand, and it restarts the daemon instead of rolling it behind the load balancer.

## Decision

`kaji rollout watch` follows a branch from one computer, builds there, and offers the build to the load balancer of every node. `kaji rollout now` does it once, and `kaji rollout status` shows the state. The code is in `packages/daemon/rollout`.

- **Source**: `git ls-remote` every 30 seconds, and a bare mirror in the work directory that is fetched only for a rollout. The user's checkout only names the remote. The first look is the baseline; merges while the watch was down count.
- **Debounce**: a rollout starts when no commit came for 2 minutes, or 10 minutes after the first one, and takes the newest commit. The waiting commit is in `state.json`, so a restart does not lose it. Builds and rollouts do not overlap: what is merged meanwhile is the next one.
- **Build**: `devrelease.BuildPlatforms` builds the CLI for the platforms of the nodes ([2026-12-26-a-rollout-builds-and-tests-at-the-same-time](2026-12-26-a-rollout-builds-and-tests-at-the-same-time.md)) from an archive of the commit, without `apps/kaji`, whose private modules a server does not have. All of these have to build, and the one of this computer has to start in an empty home, before any node is touched.
- **Order**: one node at a time, the local one first. The first failure ends the rollout, and the commit is not offered again until the next merge or `rollout now`. Nodes that already have the build keep it.
- **Target**: `rollout.target` in `config.yaml`, or `--target`, says how the binaries get to the nodes: `ssh` (the default), `r2`, `github` or `release`. The last two publish a release of Kaji ([2026-12-26-releases-from-a-local-build](2026-12-26-releases-from-a-local-build.md), [2026-12-26-github-rollouts-are-releases](2026-12-26-github-rollouts-are-releases.md)); `github` does so only in `yldm-ai/kaji`. A release reaches the nodes over SSH too and is uploaded in the background after it worked there. For the other targets the watching computer uploads the build before any node is asked. A failed upload says nothing about the build, so the commit stays pending and the upload is tried again every minute. The configuration is `json:"-"` like `event_webhook`, and holds no credentials: R2 uses the AWS variables or profile, without the metadata service of a cloud machine, and GitHub the sign-in of `gh`.
- **Uploads**: a build is named by its commit and a hash over its binaries, so an upload never changes under a node. In a GitHub repository other than Kaji's it is a prerelease, a draft until it is complete, never the latest, with a tag that starts with `kaji-rollout-`: `next-version.sh` counts only tags of the form `v0.0.0.0`, and the updaters read the latest release. Three builds stay; only names of this form are removed.
- **Finding Kaji on a node**: `sshtunnel.ProbeDaemon` looks in `~/.kaji/bin`, at the service (launchd or systemd), in the login shell and on the `PATH`, and in `~/.local/bin`, and takes the first command whose daemon runs, or else the first that is there. The build goes to the home of that daemon, which `--home` or `KAJI_HOME` may have moved. Connecting to a host still uses only `~/.kaji/bin`, where it also installs.
- **Delivery**: `sshtunnel.RunDelivered` tells the node over SSH to download the binary with `curl` or `wget`, or sends it over the connection when the target is `ssh`. It goes into the node's `daemon-builds`, has to have the SHA-256 that the command names, and its hidden `rollout apply` is run. The link is signed, valid for a short time and made when a node needs it, so buckets and repositories can be private and nodes need no credentials. It is sent on standard input, because other users of a node can read arguments; only `wget` gets it as one. The node's side of the protocol is therefore always as new as the build.
- **Health and rollback**: the load balancer does the replacement, with the same rehearsal, health check and crash trial as an update. `rollout.Apply` then watches the daemon for 30 seconds. A crash is handled by the balancer; for a daemon that hangs, which the balancer does not notice, `Apply` rolls the previous build in again.
- **`ClusterDeploy`**: the action has a name of its own because `ClusterUpdate` accepts only a newer release. It exists only between `Apply` and the balancer; `MsgClusterActionReq` does not accept it. A busy daemon makes it wait, like an update. A balancer from before this change accepts it too, but records the wait as a failure, which `Apply` recognises by the `busy: ` prefix.
- **Events**: a rollout records what happens in the Kaji home, and the daemon passes it on; see [rollout events](2026-12-27-rollout-events.md).
- **Selection**: a rolled-out development build is selected with `Repo` set to `kaji-rollout`. A selection of any other origin than this and the official releases was made by hand and is left alone without `--replace-pinned`. A service whose own binary is an older release starts the rolled-out build, as it does for an update. The installed CLI runs its commands in it by the same rule ([2026-12-26-the-cli-runs-as-the-daemons-build](../bug-fix/2026-12-26-the-cli-runs-as-the-daemons-build.md)).

## Alternatives considered

- **A self-hosted CI runner**: it keeps one release path, but the rollout still depends on the CI service, its queue and its secrets.
- **Publish every local build as an official release**: nodes would need no new code. The signing key has to be on a developer's computer, and every user's daemon gets a build no workflow made. It is therefore not the default: the target `github` or `release` has to be chosen ([2026-12-26-github-rollouts-are-releases](2026-12-26-github-rollouts-are-releases.md)).
- **Install Kaji in `~/.kaji/bin` on nodes that have it elsewhere**: the probe would stay simple. The node would then have two installations, and the service would go on starting the old one.
- **Let the nodes poll the target**: it would reach hosts without SSH. Nothing would then stop the rollout after the first node a build fails on, and a manifest in a bucket needs a signing key that every node knows, because whoever can write to the bucket would otherwise choose what the nodes run. With the SHA-256 sent over SSH the target needs no trust.
- **A public bucket address instead of signed links**: every build would be public, and each bucket would need a domain.
- **Fall back to SSH when a download fails**: it would hide a target that is set up wrongly. The node waits, and `rollout status` shows the error.
- **Let the daemon watch**: nothing else would have to run. The daemon would then replace itself in the middle of the rollout it leads, and every daemon would carry a compiler driver that few people use.
- **Send the build over the hub connection between daemons**: it would reach hosts without SSH. It needs a message with which one daemon replaces the program of another, which is a larger permission than any the protocol has.
- **Roll all nodes at once**: faster, but a bad build would take all of them down together.

## Consequences

- A merge is on all nodes some minutes after the merges pause, with no CI involved. The tests of the commit may not have finished or may fail; the health check is the only gate, except for a build that becomes a release, whose tests run first ([2026-12-26-releases-from-a-local-build](2026-12-26-releases-from-a-local-build.md)).
- The computer that runs the watch needs git, Go, SSH access to the nodes without a password prompt, and a running daemon, which has the list of hosts. With `r2` or `github` the nodes also need `curl` or `wget` and access to the internet.
- What the `github` target publishes is visible to everyone who sees the repository, and GitHub tells those who watch its releases; `rollout.github.repo` puts development builds elsewhere.
- A rolled-out build is a development build unless it was published as a release, so auto-update is off on that node, and `kaji cluster rollback` does not offer its predecessor. The node follows the rollout until someone installs a release.
- A service binary from before this change does not know the `kaji-rollout` selection. After a restart it runs its release until the watch rolls the build in again, within 5 minutes.
- Desktop apps, Windows daemons and hosts without SSH are not covered.

## Verification

`packages/daemon/rollout` tests the debounce, restarts, failures and retries in fake time, and the source and the platform builds with a real git repository. `TestR2` and `TestGitHub` upload to stand-ins for both services and let the delivery script download from them, with files that were deleted or replaced. They do not show that the real services answer the same. `TestProbeDaemon*` in `packages/sshtunnel` runs the probe against installations in each of the places. `TestRunDelivered*` in `packages/sshtunnel` runs the delivery script with `curl`, with `wget` and with neither. `TestRolloutAppliesABuildThroughTheLoadBalancer` in `apps/cli` rolls builds through a real load balancer, including one that does not start, one that crashes and one that hangs.
