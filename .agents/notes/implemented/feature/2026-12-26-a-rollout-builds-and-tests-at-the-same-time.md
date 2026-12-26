# Agent Note: A rollout builds and tests at the same time

Status: implemented

## Problem

A release of `kaji rollout` ([2026-12-26-releases-from-a-local-build](2026-12-26-releases-from-a-local-build.md)) took 7 to 12 minutes from the merge to the first node. On the computer that runs it (20 threads, `GOMAXPROCS=10`, `nice 10`, about 12 GB of free memory), commit 626ccaf5 spent 2:43 on four platform builds in a row and 7:56 on the check. Three things made the check slow:

- Its clone has a random directory, which is part of the key under which Go keeps what it compiled. Every rollout compiled all packages of Kaji again.
- The tests of `packages/daemon/server` ran one after the other for about four minutes and used 31 seconds of processor time in three and a half. They wait for daemons, timers and processes. One test with 12 independent scenarios took 71 seconds of that.
- The check began only when all platforms were built.
- 12 of the last 24 merges changed only the desktop app, which none of these tests reach, and each paid for all of them.

## Decision

- **Side by side**: `Source.buildAndCheck` runs `devrelease.BuildPlatforms` and `Source.Check` at the same time. The first one that fails ends the other. A build is signed, and a node is touched, only after both passed.
- **Only the platforms of the nodes**: `rollout.platforms` or `--platforms` names them. Without either, `Fleet.Platforms` asks every host over SSH at the same time when the build starts. A host that is off counts with its last answer, kept in `platforms.json`. While one never answered, all of `protocol.RolloutPlatforms` are built, so no host is left out without a word. The platform of this computer is always built, because the build is tried out here. Windows is not among them: no Windows host takes a build.
- **The rest of a release comes later**: `Promoter.Complete` builds the Mac and Linux platforms that no node has, builds the signing tool and signs the index in the background, after the nodes run the build and before the upload. It works in a folder of its own and leaves the files of the nodes alone. Every release therefore still has a command for each platform; the Windows one is carried over as before.
- **Nothing to test, no test**: `Check` hashes the names and contents of all files of the commit except those that `tested` (`check.go`) leaves out: the desktop app, the website, the documents and the notes. When the hash is that of the last commit that passed, with the same version of Go, the check is over. The files that are left out are deleted from the clone in which the tests run, so a test that needs one fails instead of missing a change of it. A new folder counts as tested until somebody lists it.
- **Everything else in full**: for any other commit all tests run. Results are never taken from Go's cache.
- **Compiled once**: the check uses `-trimpath`, which keeps the directory out of the key.
- **Compile first, then run**: `go test -c` links the test programs, all 84 in 41 seconds, and the check starts them itself, from the directory of their package as `go test` does. `go test` has one limit for both, `-p`: high enough for tests that wait, it links more programs at the same time than the memory holds, and low enough for linking, the tests queue. The packages in `split` (`check.go`) are compiled first, and their tests run while the others are compiled.
- **Long packages in parts**: the tests of the packages in `split` are divided between several processes. The last part is told what to leave out instead of what to run, so a test that nobody listed still runs. A package that is renamed runs in one part.
- **Limits**: the check and the platform builds each get half of `GOMAXPROCS` and at most half of the free memory (`devrelease.Lanes`), because linking the CLI takes 2.4 GB and the computer runs other work. The tests, which mostly wait, get twice `GOMAXPROCS` processes.
- **Failures**: a part with a failed test is repeated once when nothing else of the check runs, and only a second failure stops the release, as before.
- **Times in the log**: the watch logs how long the platforms and the check took, and which package had the longest part.

## Alternatives considered

- **Test only the packages a merge affects, or reuse Go's test results**: of the other 12 merges, most would skip some packages too. Go checks the files a test read only inside of its own module, and tests of the daemon read `.github/scripts` and `apps/kaji/nsgo.yaml`, so a release could pass with the result of an older script. `packages/daemon/server` also depends on nearly everything, so most merges would run the longest package anyway.
- **Move the tests off the way to the nodes and only hold back the publication**: the nodes would have the build a minute sooner. They run it as a release with a number that is then used up, and a commit that fails its tests would already work on six computers.
- **Publish a release with the platforms of the nodes only**: nothing would have to be built later. The updaters and installers of everybody else read the latest release, and those on a platform it lacks could neither update nor install.
- **Take the platforms from the hub**: it needs no SSH. The list of hosts says nothing about their platform, and it would take a change of the protocol to learn it.
- **Keep one checkout for all rollouts**: it makes the directory stable without `-trimpath`. Tests write and commit in it, so it would have to be cleaned, and a mistake there would show as a test that passes or fails for no visible reason.
- **`t.Parallel` in the server tests**: it needs no processes of its own. 61 places in that package set environment variables, which Go forbids in parallel tests. Only the scenarios of `TestStudioManagedCompany`, which do not, run in parallel.

## Consequences

- The gate is the same as before: a release is signed only when all tests and `go vet` passed for exactly the files they reach.
- A test that depends on the time, the history of the repository or something on the computer is not run again for a commit that changes only the desktop app.
- A Mac or Linux platform that no node has can fail to build after the nodes already run the commit. The release is then not published, and the log and `kaji rollout status` say why.
- A host with a platform that no build had is skipped until the next merge.
- More processes run at the same time. Tests that read the load of the computer can fail then, and are repeated.
- `split` is kept by hand. When another package becomes the slowest, the log shows a longer check but nothing breaks.
- The rollout to the nodes, about 45 seconds for each, 30 of them the health check, is unchanged.

## Verification

`TestDividedTestsAllRunOnce` covers that the parts run every test once, including one that is not listed. `TestCheckRunsTheTestsOfACommit` covers failing, moody and suspicious commits in a package that is split, a commit that changes only the desktop app, and a test that reads the desktop app. `TestFleetPlatforms` covers hosts that are off, never answered or take no builds. `TestReleaseIsCompletedAfterTheNodes` covers the platforms that are built later. `TestTimeOfARelease` builds and checks a real commit when `KAJI_ROLLOUT_TIMING` names a repository, without signing it or giving it to a node.
