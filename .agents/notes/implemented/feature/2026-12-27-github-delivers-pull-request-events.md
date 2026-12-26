# Agent Note: GitHub delivers pull request events where it can reach the daemon

Status: implemented

## Problem

The control center [reads repositories every 30 seconds](2026-12-26-pull-request-events.md), because most daemons have no address that GitHub reaches. One that has a public address still polls and learns of most things late. To find conflicts it asks for every open pull request in turn, because a push to the base branch does not update the pull requests that it breaks.

## Decision

`pull_request_events.webhook` (`listen` and `secret`) opens a port for GitHub's webhooks, and with it no repository is read at an interval.

- **One state, two sources.** A delivery goes through the same `repo.apply` as a read (`Watcher.Deliver`), so what is reported once, who owns a pull request, the digest and both outbound webhooks do not know where a change came from. Repeated and late deliveries change nothing, because the time of the last update decides. No list of delivery IDs is kept.
- **A port of its own.** It serves `POST /hooks/github` and nothing else, as the [control pages](2026-12-26-control-pages-on-the-network.md) do. The config is refused without a secret of at least 16 characters, and only `X-Hub-Signature-256` counts. The answer is sent after the events are saved.
- **Deliveries say when to look, not what the checks say.** A check event names one check; whether a commit passed takes all of them. Its checks are read 3 seconds after the first of a burst.
- **Conflicts are asked for.** GitHub sends no event for them. After a push to a base branch, and when a pull request is opened, pushed to or gets another base, one GraphQL request reads `mergeable` of all open pull requests into that branch. GitHub computes it only when asked, so the question is repeated with growing waits, at least twice and at most six times. The answer goes into the same field as that of the polling mode, so `pr.conflict` means the same in both.
- **Reviews and base branches work the same way.** `pull_request_review` and `pull_request_review_comment` cause one read of the comments, so that a review with ten comments is one event as in the polling mode, and a push to a base branch causes the comparison of the pull requests into it. A webhook without the two review events sends everything else.
- **One read when the port opens.** GitHub does not repeat failed deliveries, and a restart of the daemon misses some. The read goes back to the last read and not to the last delivery, so that a later delivery does not hide a lost one. It is tried again until it works.
- **The webhook is the consent.** A repository that delivers is followed without a session and without being listed.

## Alternatives considered

- **The webhook endpoints of schedules** (`/hooks/schedules/`): exist, with signatures and receipts. They start a session for each event and are on the daemon's own port, which must not be open to the internet.
- **Treating a delivery only as a reason to read the repository**: the least code. GitHub's list can lag behind its own webhook, and with nothing that reads again the change would be lost until the next delivery.
- **Keeping a slow poll as a safety net**: finds lost deliveries without a restart. The point of the option is that nothing is polled, and GitHub shows failed deliveries and can repeat them by hand.
- **Asking for each pull request over REST**, as the polling mode does: conditional, so an unchanged answer is free. A push can change all of them, and the question is repeated, so it would be many requests at once where GraphQL needs one.
- **TLS on the port**: protects the content on the way. It needs a certificate and its renewal, which a proxy in front does already.

## Consequences

- A repository without a webhook is only read when the port opens while this option is on.
- A delivery that is lost while the port is open is found at the next opening, or when somebody repeats it at GitHub.
- Checks and conflicts need a GitHub sign-in; the other events come from the delivery alone.
- `pr.checks_passed` is sent in both modes. Receivers without a list of events get it without asking.

## Verification

`deliver_test.go` in `packages/daemon/repowatch` covers each event, repeated and late deliveries, a lost one, a restart, and that GitHub is not asked while nothing is delivered. `github_hook_test.go` in `packages/daemon/server` posts signed and forged deliveries to the open port and follows them to the control center's webhook. `TestGitHubHookNeedsASecret` covers the config.
