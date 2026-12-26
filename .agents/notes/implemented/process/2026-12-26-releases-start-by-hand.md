# Agent Note: Releases start by hand, without tests

Status: implemented

## Problem

Every merge to main started a release on GitHub: a macOS runner for up to 90 minutes, Apple's notarization and a new version for every user, many times a day. `kaji rollout` builds a merge on a developer's computer and brings it to their daemons without any of that ([2026-12-26-local-daemon-rollout](../feature/2026-12-26-local-daemon-rollout.md)), so the automatic release no longer earns its runners.

A release that waits for tests also waits for the machines that run them. #413 stopped releases from waiting for CI, and since #417 and #423 no pull request or merge starts it.

## Decision

No push starts a release. `.github/workflows/release-on-main.yml` and `.github/workflows/backend-release.yml` have `workflow_dispatch` as their only trigger. Daemons get a new version in one of three ways:

- **Local build**: `kaji rollout` builds on one computer and delivers over SSH, or through a Cloudflare R2 bucket. This is the usual way for the developers' own computers.
- **Official release**: `gh workflow run release-on-main.yml` tags the newest commit of main and starts `backend-release.yml` on the tag. This is the way to all other users.
- **Official release from a local build**: `kaji rollout --target release` or `--target github` publishes the build as a release once it works on the developers' computers ([2026-12-26-releases-from-a-local-build](../feature/2026-12-26-releases-from-a-local-build.md)). Somebody has to choose the target. Without the signing key, which only `release` insists on, other users' daemons cannot install it ([2026-12-26-github-rollouts-are-releases](../feature/2026-12-26-github-rollouts-are-releases.md)). With `rollout watch` every pause between merges then makes a release.

A pushed `v*` tag starts nothing either. A GitHub release made by hand creates such a tag, and the workflow would build for it and then fail, because the release exists.

No test decides whether the workflow publishes a release: `backend-release.yml` must not run `go test` or wait for another workflow's result. `.github/workflows/ci.yml` holds the tests and starts only by hand: `gh workflow run ci.yml --ref <branch>`. Authors run the tests of what they change before they merge. `kaji rollout` does run tests before it publishes a release, because `rollout watch` releases without anybody choosing the commit.

What still stops a release are checks of the release itself: the secrets are set, the version is new and is raised when `MinProtocolVersion` is, the macOS signature and notarization are valid, the command reports its version, and the update manifest is signed. An installed app or daemon could not update to a release that fails one of these, or older ones would be cut off by it.

## Alternatives considered

- **Release every merge**: users get each fix within the hour and nobody has to remember to release. It takes a macOS runner for every merge, and the developers' daemons no longer need it.
- **Keep the trigger on `v*` tags**: pushing a tag is a deliberate act, and it is one command less. It collides with releases made by hand, and starting the workflow on the tag does the same.
- **Keep the test of `packages/daemon/backendrelease` in the release job**: that package reads the update manifest, so a bug in it can keep daemons from updating, and the test is small. It is still a test that can hold a release back, and the manifest itself is checked after it is signed.
- **Run CI beside the release and only report its result**: it would show a broken main without delaying anything, but it takes runners for a result nobody waits for.

## Consequences

- Merges take no release runners, and a broken merge does not reach users by itself.
- Users who do not run `kaji rollout` get fixes only when somebody starts a release or rolls out a signed one. Nothing reminds anybody to do so.
- A local build is a development build unless the target is `github` or `release`: it is not signed as a release, and a daemon that runs it does not update itself to releases. Desktop apps, Windows daemons and hosts without SSH are only reached by a release.
- Nobody is told that main fails its tests until somebody runs them.

## Verification

`release-on-main.yml` and `backend-release.yml` have no trigger but `workflow_dispatch`, and contain no `go test` and no job that needs one of another workflow.
