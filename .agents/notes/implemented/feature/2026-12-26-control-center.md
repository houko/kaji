# Agent Note: One daemon is the control center of its hosts

Status: implemented

## Problem

A manager that gives out work to several computers, such as an agent behind a webhook, has to poll each daemon or set an event webhook on each, and put the streams together itself. A lost host sends nothing at all. The manager also has no memory across its own restarts: when it gives out the same issue twice, two sessions work on it.

## Decision

A daemon with `control_center.enabled` follows its connected hosts, keeps a register of tasks and posts to one webhook.

- **The center watches its hosts.** It sends `control.watch.request` over the links that `hub.LinkManager` holds already, and a daemon answers with its state and then pushes `control.event`. Every daemon answers, so the role is set in one place only.
- **Events are numbered per run of a daemon** (`epoch`, `sequence`). After a lost link the host sends what was missed from a bounded log in memory. After a restart, or when the log no longer reaches back, the center compares the states and reports the difference.
- **The link says who a host is.** The center overwrites `serverId` and `hostName`, and accepts only types in `EventWebhookTypes` from a host. `session.question`, `session.stuck`, `host.offline`, `host.online`, `control.digest` and `control.test` are its own.
- **`event_webhook` is separate.** It reports on its own daemon, with all events by default. The center has its own sender and sends only `DefaultControlEvents` by default. The digest is switched by `digest_interval` alone. What the center holds back, and how it reports a session nobody answers, is in [its filter](2026-12-26-control-center-reports-what-matters.md).
- **A task key has at most one session that nobody archived.** Registering it again answers with that session whatever its state, also while its host cannot be asked. Only `override` starts another, and it leaves the first one alone. A session that the daemon archived because it was finished keeps its key, see [finished sessions leave the list](2026-12-26-finished-sessions-leave-the-list.md).
- **The creation is stored before it runs**, with its idempotency key. One that failed halfway, or whose outcome is unknown, stays pending, and registering the key again replays the stored request, not the new one. A creation known to have left nothing frees the key.
- **Tasks name a host by `serverId`**, so they survive a host that is removed and added again. They follow `LabelMovedTo` when a session moves.
- **Placement stays flat.** A task that asks for `--on auto` goes through `placeWorkspace` like every other request. The center never chooses a host and changes nothing on one.

What each session does, and the query for it, is in [the progress of sessions](2026-12-26-session-progress.md). How a new version of Kaji gets to the hosts is in [rollout events](2026-12-27-rollout-events.md). What happens to pull requests is in [pull request events](2026-12-26-pull-request-events.md). The page that shows this state on a phone, and who may open it, is in [the control pages](2026-12-26-control-pages-on-the-network.md).

A client needs `daemon.read` for the status and the digest, `workspace.manage` to register, and `daemon.manage` to send the digest or to bind a session of another host.

## Alternatives considered

- **Hosts push to a center they are configured with**: works when the center cannot reach a host. It needs a second registration, a credential on every host and a queue there, while the links exist, authenticate both sides and reconnect by themselves.
- **The center receives the event webhooks of its hosts**: no new message. A webhook has one URL, which the user may need for something else; it cannot tell a quiet host from a lost one, and a lost delivery cannot be asked for again.
- **A task lives in a session label**: no table. A label is on the host, so whether a key is taken could not be answered while that host is away, which is when a duplicate is most likely.
- **A finished session frees its key**: a retry after the work is done would then do it again. Somebody who archives the session says that it is done with.
- **Digests on a cron schedule**: could be sent at 9:00. An interval is one value and needs no time zone; the manager can ask for a digest whenever it wants with `control digest --send`.

## Consequences

- The manager needs one webhook and one command, and hosts need only a current version. An older host is shown with an error that says so.
- The center has to be able to reach its hosts. What it knows of them outlives a restart ([delivery](../bug-fix/2026-12-26-webhook-events-survive-restarts.md)).
- The first event of a new session can be sent before the task is bound to it and then has no `taskKey`.
- A changed `control_center.enabled` is taken up within 5 seconds of the config reload.
- A start that failed halfway, for example for a provider that is not installed, has to be overridden to change what it asks for.

## Verification

`control_center_test.go` in `packages/daemon/server` runs a center with two hosts through a lost link, an outage and a restart, and covers the question, the digest schedule and the role being switched off. `control_tasks_test.go` covers concurrent registration, override, failed and lost creations, a moved session, a host that is away and the permissions. `TestCLIControlCenter` covers the commands with `--on auto`.
