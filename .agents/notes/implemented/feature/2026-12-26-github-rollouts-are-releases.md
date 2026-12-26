# Agent Note: The rollout target `github` publishes releases of Kaji

Status: implemented

## Problem

`kaji rollout --target github` put each build of `yldm-ai/kaji` in a prerelease such as "Rollout 0.2.0.171-dev.61" with the tag `kaji-rollout-<commit>-<hash>` ([2026-12-26-local-daemon-rollout](2026-12-26-local-daemon-rollout.md)). The releases page filled with development builds, and the version marked as latest fell behind what the maintainers' computers ran. The target `release` numbers and promotes builds, but it refuses to start without the signing key ([2026-12-26-releases-from-a-local-build](2026-12-26-releases-from-a-local-build.md)), which the computer that runs the watch does not have to hold.

## Decision

When the followed repository is `yldm-ai/kaji` and the builds go to its own releases, `github` uses the code of the target `release`: the version comes from `next-version.sh` (`v0.2.0.171`, then `v0.2.0.172`), the build is uploaded in the background when a node runs it and none failed, and is then the latest release. The desktop files are carried over, because the website and the installed apps read them from the latest release.

- **The key is optional for `github`**: with `NSGO_UPDATES_KEY` the release has the signed `kaji-backend.yaml`. Without it that file is missing, the notes of the release say so, and `kaji rollout` warns when it starts. A key that installed daemons do not trust is an error and never leads to an unsigned release. `release` still needs the key.
- **A build is signed when a key appears**: a finished build without an index is built again if it is not published yet.
- **Other repositories get development prereleases as before**: this holds for forks and for `rollout.github.repo`.

## Alternatives considered

- **Require the key for `github` too**: every release would be installable by all daemons. A rollout on a computer without the key would then publish nothing, and `github` would be a second name for `release`.
- **Carry over the `kaji-backend.yaml` of the release before**: the file would be there, but it is signed for another version and other binaries, so daemons refuse it all the same, with a more confusing error.
- **Number the builds in other repositories too**: their tags cannot point to the commits, so `next-version.sh` cannot tell what is released. A node also takes a build with a release version for one from `yldm-ai/kaji` and updates itself from there, which would replace the build of a fork.
- **Skip the prerelease stage**: the release would be the latest one before any computer has run it.

## Consequences

- An unsigned latest release does not reach other users. Their daemons see the new version and report that they cannot install it, until a signed release follows. A computer that runs an unsigned version cannot install Kaji over SSH on a host of another platform, for which it needs a signed command.
- Each rollout copies about 0.5 GB of desktop files and needs `bash`, `gh` and a Mac or Linux computer. A commit that raises `MinProtocolVersion` without a new MAJOR.MINOR.PATCH is refused, as in the workflow.
- Prereleases that earlier rollouts left in `yldm-ai/kaji` are not removed.

## Verification

`TestGitHubTargetPublishesReleasesOfKaji` covers which repositories get releases, and a wrong key. `TestUnsignedReleaseBecomesTheLatest` publishes and promotes to a stand-in for GitHub. `TestReleaseBuildsAreNumberedLikeTheWorkflow` covers the numbers, and a build from before the key was there. They do not show that GitHub itself answers the same.
