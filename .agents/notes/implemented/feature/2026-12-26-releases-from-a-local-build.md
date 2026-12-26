# Agent Note: `kaji rollout` can publish its build as an official release

Status: implemented

## Problem

`kaji rollout` brings a merge to the nodes that one computer reaches over SSH ([2026-12-26-local-daemon-rollout](2026-12-26-local-daemon-rollout.md)). Everybody else, and a node that is off during the rollout, gets it only from an official release, which takes the release workflow and its macOS runner ([2026-12-26-releases-start-by-hand](../process/2026-12-26-releases-start-by-hand.md)). A rolled-out development build also stops updating itself, so such a node depends on the watch from then on.

## Decision

With `rollout.target: release`, or `--target release`, the build is the next official release. The target `github` does the same without insisting on the key ([2026-12-26-github-rollouts-are-releases](2026-12-26-github-rollouts-are-releases.md)). The code is `packages/daemon/rollout/target_release.go` and `packages/daemon/backendrelease/sign.go`.

- **Same rules as the workflow**: `next-version.sh` and `carry-desktop.sh` are run from the commit that is released, so the number and the carried files have one owner. The CLI is built with the release channel and without a development revision. The desktop files and the Windows CLI are those of the latest release, as in a workflow run without desktop targets.
- **Same trust as the workflow**: daemons accept only an index signed with the key whose public half is `backendrelease.PublicKey`. `NSGO_UPDATES_KEY` holds the secret one. `kaji` checks at the start that it is the right key, removes it from its environment, so that builds and SSH do not inherit it, and gives it only to `nsgo sign`, which is built from the same commit. The signed index is verified as a daemon does before anything is uploaded.
- **Tests before the key**: `Source.Check` runs `go vet` and the tests of the backend and the CLI, those of the job `backend` in `ci.yml`, beside the builds for the platforms and before anything is signed or uploaded ([2026-12-26-a-rollout-builds-and-tests-at-the-same-time](2026-12-26-a-rollout-builds-and-tests-at-the-same-time.md)). Packages that fail are tested once more, and the log names those that passed then: with thousands of tests, one that fails once in 200 runs would otherwise hold a release back until the next merge. When they fail again, the rollout fails and uses up no version number, and the commit is tried again only with the next merge or `kaji rollout now`. They run in a clone, because some tests look at the history, and with an empty home and without the `KAJI_`, `XDG_` and `GIT_` variables, so that they cannot reach the Kaji and the sign-ins of the person who runs the rollout. Development builds are not checked: they reach only that person's computers.
- **Nodes first, GitHub last**: the nodes receive the build over SSH from the computer that built it, as with the target `ssh`. After a pass in which at least one node runs the build and none failed, it is uploaded: the release is a draft until all files are there, then a prerelease, and `Promote` makes it a full release and the latest one, unless a newer one is out. Updaters read only the latest release, so no other daemon sees the build earlier. 
- **The upload holds nothing back**: it is a copy for everybody else, so a goroutine of its own does it while the next merges are built and rolled out. It has its own file, `publish.json`, tries again every minute after a failure, and goes on after a restart. When newer builds worked on the nodes during an upload, only the newest of them follows, so GitHub can leave out versions. `kaji rollout now` ends with one try and leaves the rest to the next watch.
- **Numbers are counted here too**: `next-version.sh` counts from the tags at GitHub, which come late or never. `state.json` keeps the highest release version that was offered to a node, and the next build is numbered above both.
- **Nodes that are busy or out of reach do not hold the promotion back**: their updaters install the release.
- **Selection**: a node that got a release has the official repository in its selection, so it goes on updating itself.
- **Nothing published is removed or replaced**: a tag that exists without the same files stops the upload. Only drafts that a rollout began are removed. A cached build whose number another commit took is built again with the next number.

Only the repository `yldm-ai/kaji` on github.com can be the source, because daemons update from no other.

## Alternatives considered

- **Start the release workflow from the rollout**: the key stays in the Actions secrets and the macOS commands get their Developer ID signature. It needs the runners and the queue that a local rollout is meant to avoid.
- **Publish as the latest release at once and let all nodes update themselves**: it needs no delivery over SSH. A build that does not start would reach every user at the same time, and only their load balancers would catch it.
- **Sign with a second key for local builds**: a stolen one could be revoked alone. Installed daemons trust one key, so none of them would take the first such release.
- **Release without tests, as the workflow does**: somebody starts the workflow for a commit they chose. `rollout watch` releases after every pause between merges and nobody looks at the commit, and main has failed to compile several times when pull requests met.
- **Run a failed test again**: one that fails now and then would hold back fewer releases. It would also hide it, and the next merge or `kaji rollout now` tries again anyway.
- **Upload first and let the nodes download from the release**: this was the first version. The nodes waited for an upload and for GitHub, although the computer that has the build reaches all of them, and a build that failed on a node stayed on GitHub as a prerelease.
- **Wait for all nodes before the promotion**: a laptop that is closed for a week would hold back a release for everybody.

## Consequences

- Whoever holds the key and runs this publishes to every user. The tests of the backend and the CLI and the health check on the nodes are the only gates; the tests of the desktop app are not run, because they need its private modules.
- A test that fails on the computer that runs the rollout holds back all releases from there until it is fixed. A release also comes some minutes later.
- The commands for macOS are not signed with a Developer ID or notarized, so macOS may ask again for permissions it had granted. The notes of the release say so.
- A build that fails on a node leaves nothing on GitHub, but its number is used up.
- Each release uploads about 0.6 GB of desktop files of the one before again. They are kept in `carried` in the work directory under their SHA-256 and only downloaded when they changed: GitHub sent an installer that was uploaded a few minutes before at 30 kB/s, twice, while the same file of an older release came at 49 MB/s.
- A rollout and a workflow run at the same time can pick the same number. The one that comes second stops at the existing tag. If the nodes have the rollout's build by then, that version is not published, and the next merge gets a higher number.

## Verification

`TestRelease` uploads to a stand-in for GitHub and covers an upload that breaks off, the carried files, a foreign draft and a taken tag, and the promotion with an older and a newer latest release. `TestOnlyABuildThatWorksIsReleased` covers in fake time when a rollout uploads and promotes. `TestASlowUploadHoldsNothingBack` covers three merges that reach the nodes during one upload that hangs, the version that is left out and a restart. `TestAnOfferedNumberIsUsedUp` covers the local count. `TestHostsReceiveAReleaseFromThisComputer` covers that a release goes to the nodes over SSH. `TestSignedIndexIsAccepted` signs with the real NSGo command and a throwaway key. `TestReleaseBuildsAreNumberedLikeTheWorkflow` runs `next-version.sh` in the mirror. `TestCheckRunsTheTestsOfACommit` covers a failing test, a finding of `go vet` and the empty home. None of them shows that GitHub itself answers the same.
