# Agent Note: The control center watches the pull requests of its sessions' repositories

Status: implemented

## Problem

A manager behind the control center learned that a session was done, but of its pull request at most that it was merged, and only when the session had opened it itself and the daemon had recognized that. It had to poll GitHub every 15 minutes for the rest, and missed merges in between.

## Decision

`packages/daemon/repowatch` reads the pull requests of whole repositories, and the daemon turns what changed into the events `pr.opened`, `pr.merged`, `pr.closed`, `pr.review_requested`, `pr.checks_failed`, `pr.checks_passed`, `pr.conflict`, `pr.conflict_resolved`, `pr.behind`, `pr.ready_for_review` and `pr.review_comment`. Where GitHub can reach the daemon, [its webhooks](2026-12-27-github-delivers-pull-request-events.md) replace the reads at an interval.

- **The control center watches, not its hosts.** It takes the repositories from the sessions of all hosts, which now report `repository`, `branch` and `pullRequests` in `HookSession`. A repository in use on three hosts is read once, and there is nothing to deduplicate between hosts. A daemon that is no center watches for its own sessions, and only when its `event_webhook` takes one of the events. Without a receiver GitHub is not asked.
- **REST with ETags.** One request per repository and interval lists the pull requests by last update, and an unchanged answer (304) is free. More pages are read back to the last update seen. The checks of an open pull request are two more conditional requests, and whether it can be merged is a third, for at most 20 pull requests in one read.
- **The list every 5 seconds, the rest at the interval.** A manager is to hear of a merge within seconds, and its receiver must not ask. The list is one conditional request that costs nothing while nothing changes, so it is looked at every 5 seconds. Checks take requests for each pull request and stay at `pull_request_events.interval`, 30 seconds by default. A new list has the reviews and base branches read at once. A merge or a new commit has the merge states read up to three times, 10 seconds apart, because GitHub works them out after it was asked.
- **The poller of `prwatch` paces it**, in an instance of its own: two requests at a time, exponential backoff for each repository, and a pause of all until the reset after a limit. Its quota is REST's, not the GraphQL one that the badges use, so the two do not pause each other. Below a fifth of the hourly quota the checks wait, below a twentieth everything does, because the user's other tools share it.
- **The end of a turn asks for a read.** A session has most likely opened or merged a pull request then, so its repository is read within seconds (`Watcher.Soon`), at most every 5 seconds. The interval covers what happens elsewhere.
- **A conflict is a transition.** `pr.conflict` is sent when GitHub said before that the pull request can be merged, or when it is new. GitHub works the answer out after it was asked, so an unknown one changes nothing. A conflict from before the watch is not sent.
- **Behind the base branch is a transition too.** One conditional request reads the newest commit of each base branch. When it or a head changed, `compare` counts the missing commits, but only for pull requests that were up to date: one that is behind stays so until it is pushed to. A busy base branch therefore sends one `pr.behind` for each pull request and not one for each merge, and costs at most 20 comparisons in one read. The second page of `compare` is asked for, because the first one has all changed files.
- **What reviewers say comes in one event for each pull request and look.** GitHub makes a review and a comment for each line at the same time, which would be ten events for one review. The comments on code of the whole repository are one conditional request. The reviews are read only for pull requests that were updated since, as a review does. An ID tells what is new, and what was said before the first look, such as before an update of Kaji, is not sent. The text is cut to 300 characters and goes through the same redaction as errors.
- **GitHub's clock decides what is new.** The first read takes over the open pull requests silently and notes the time of the answer. A pull request seen for the first time is reported when it was created or closed after that.
- **The state is on disk** (`pull-request-events.json`), written before the events are sent. A restart, which a merge often causes when Kaji works on itself, neither repeats nor loses one. After three days without a read the watch starts over, so that nobody gets a flood of old events.
- **A failure is reported once for each commit**, and again only after nothing failed in between. Canceled runs are no failure, since a push cancels those of the commit before.
- **The owner is the session that opened the pull request**, else the one known from before, else the one with its branch checked out. It is remembered, and a repository is watched for a day after its last session, because a merge can archive the session first.
- **A merge has two sources and is sent once.** The daemon of the session that opened a pull request reports the merge from the link it keeps, which also covers GitLab and Gitea, as [the filter](2026-12-26-control-center-reports-what-matters.md) describes. That report goes through the same state (`Watcher.Merged`): the first source sends, with the title when it is known, and the other finds the pull request merged already.
- **The digest holds the events since the last periodic one**, and events are news, so a digest with some is sent. Reading or sending a digest by hand does not use them up.

## Alternatives considered

- **Everything every 5 seconds**: simpler. With 20 open pull requests it is more than 700 requests a minute, and GitHub slows a client down at 900.
- **`pr.behind` again whenever the distance grows**: more exact. In a repository with many merges it is an event for each open pull request at each merge, and whoever has to update the branch knows already.
- **`mergeStateStatus` of GraphQL for being behind**: one request for all pull requests. It says `BEHIND` only where the branch protection demands an up-to-date branch, and hides it behind other obstacles.
- **Comments in the conversation as well**: most of them are written by bots and by the agents themselves. The code review is what a session has to answer.
- **GitHub webhooks**: arrive at once and need no polling. They need an address that GitHub reaches and admin rights in every repository, which a daemon on a laptop does not have. They are therefore an option and not the default.
- **The repository's events API** (`/repos/{owner}/{repo}/events`): one feed with everything. GitHub documents a delay of 30 seconds to 6 hours for it, and it has no check results.
- **Every host reports on its own repositories**: works when only the host has access. The same merge would then arrive once for each host and use up the same quota as many times.
- **Subscribing to each pull request with `prwatch`**: exists, but needs the URL first, so it finds none that somebody opened elsewhere.
- **A second family of events beside `pr.merged`**, such as `pull_request.*`: no change to an event that exists. Every merge of a session's pull request would then arrive twice under two names. `pullRequest` keeps the fields it had and gets more.
- **Watching all registered projects**: many are clones of other people's projects, whose events are noise. The repositories of sessions are the ones being worked in, and others can be listed.

## Consequences

- The control center needs a GitHub sign-in that can read the repositories of its hosts. `kaji control status` shows the ones it cannot read.
- An `event_webhook` without `events` gets the new events too. A `control_center.events` that lists events does not get them until they are added.
- A session on a host that changes its branch in the middle of a turn is matched after its next event, and one that opened a pull request after its turn.
- A session of a fork is matched, but its upstream repository has to be listed in `pull_request_events.repos`.
- GitHub Enterprise and other forges are not watched.

## Verification

`glance_test.go` counts the requests between two full reads and follows a merge to the conflict that it causes. `more_test.go` covers drafts, reviews and comments, base branches that move, taking turns, an update from a state file without them, and the same in webhook deliveries. `repowatch_test.go` runs the watcher against a GitHub in `githubtest` through each event, conflicts, reruns, restarts, several pages, the limits, a merge known from both sides, and what a quiet repository costs. `pull_request_events_test.go` in `packages/daemon/server` follows pull requests of a session on the center and one on a host into the webhook, the event webhook and the digest.
