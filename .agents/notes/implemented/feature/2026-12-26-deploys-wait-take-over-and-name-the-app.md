# Agent Note: A deploy can wait for somebody, take an app over and call it something else

Status: implemented

## Problem

`nsgo-deployer` 0.2 deploys with Argo CD, takes over an app that something else created, runs a command before a new version starts and lets a target name the app. Three of these do not fit what the deploy requests could say: a deploy may be done although nothing new runs yet, a refusal may have a way on, and the app of a target may not be the app of the file.

## Decision

- **Waiting is not a failure.** An apply that made its changes and waits for something outside, such as a pull request to be merged, ends with the code `deploy_pending`. The panel and the toast say "Not deployed yet" with the reason. `kaji deploy apply` still ends with an error, as a script must not take the new version for running, and its data has `pending` beside `applied: false`. A plan has `notRunning` for the time between the change and its rollout.
- **Taking over is asked for each time.** A refusal with `deploy_adoptable` is the only one that offers it. `DeployPlanRequest.Adopt` carries the name of the app, which has to be that of the target, and only a deploy accepts it: a destroy with it would delete what others made. The panel opens another target for that one plan (`client.NewDeployTakeOver`), and the command has `--adopt` on `plan` and `apply` and mentions it nowhere else.
- **A target says what the app is called there.** The daemon fills `DeployTarget.App`, and every request about the target uses that name. `DeployProject.AppName` falls back to the file's name for daemons that do not send one.
- **A stop hides only the plain cancellation.** If the platform says more, such as that a release command may still run, that text reaches the user.
- **The daemon waits for plans too when it closes.** With Argo CD a plan runs the user's git in a temporary folder.
- **Argo CD plans have a limit of their own**, `argoPlanLimit`, because the library allows 10 minutes to fetch the repository. The client and the command wait longer than the daemon.
- **What nobody reads is bounded.** A release command can print without an end while the app is closed, so an apply keeps about 4 MiB of unread events and drops the oldest that are not about a change being done or undone.

## Alternatives considered

- **`pending` as a success of the command**: scripts would go on with a version that does not run.
- **A setting in `nsgo-deployer.yaml` that allows taking over**: it would stay in the file and allow it for the next app and for a destroy, and a project file may come from a stranger.
- **Accepting the file's name for a target that has its own**: an older app would then show one name and destroy the other. It is refused with the advice to update.
- **Binding the panel to the image of the project file**, so that it knows when the new version has arrived: the file can change after the target was picked. The library compares with the image that ran when the plan was shown.

## Consequences

- An app older than the daemon cannot use a target that has its own name, and shows `deploy_pending` as a failure with the right reason.
- The git, `gh` and kubeconfig of the user who runs the daemon reach the repository and the cluster of an Argo CD target. The library speaks only https and ssh to it and accepts no credential in its address.

## Verification

`TestDeployTakeOver` and `TestDeployErrorsCrossTheWire` in `packages/daemon/server`, `TestTargetNamesTheApp`, `TestArgoCDTarget`, `TestCloseWaitsForAPlan`, `TestStoppedApplySaysWhatMayStillRun` and `TestApplyHistoryIsBounded` in `packages/daemon/deploy`, `TestDeployCLIChanges` in `apps/cli`, and `TestKajiAcceptDeployTakeOver` in the app.
