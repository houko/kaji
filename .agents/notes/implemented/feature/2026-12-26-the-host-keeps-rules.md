# Agent Note: The host keeps rules and gives them to every session

Status: implemented

## Problem

A rule the user adopted lived in the storage of one app. The app attached it to the sessions it started, so a session of a board, a schedule, a workflow, a bot, a swarm or the command line, and one started from another device, never heard of it. What the user had approved once was forgotten exactly where nobody was watching. The list in Settings could only switch a rule off: its text could not be corrected, nothing could be deleted, and a rule could not be written without a message that gave rise to it.

## Decision

- **The daemon stores rules** (`rule.list`, `rule.save`, `rule.delete`) and adds those that apply to every session it creates, before the ones the request carries. A session keeps the snapshot it started with, as before.
- **The app writes to its own book first and moves the rule from there.** A rule leaves the book only after the host has answered with it. So rules adopted before this change move by themselves, with their IDs and also those that are switched off, and nothing is lost when the host is away, older, full, or does not let this user change rules: the app then goes on attaching the rule to the sessions it starts, and Settings says so.
- **The higher version of a rule wins** wherever two copies meet, and a deleted rule stays as an empty row, so that an old copy does not bring it back. When somebody else changed a rule first, the text the user wrote comes back as a suggestion to review.
- **A rule shows who wrote it.** The daemon fills in the author from the connection. Settings and the instructions a session shows name the author when it is somebody else, so a rule on a shared computer never steers another person's session unseen.
- **Rules for all hosts travel only with their author.** The app takes over a rule for all hosts only when its own user wrote it, and gives such rules to a host only when the user owns the host. A guest's rules for all hosts stay attached to the guest's own sessions.
- **Rules of a project take the permission to manage workspaces, those of the host and of all hosts the one to manage the daemon.** The `kaji rule` command writes them too, except from within a session: a session proposes a rule and the user decides.
- **A session can start without rules** (`kaji run --no-rules`, `noRules` of `create_session`), for a reviewer that must not know what the author was told.

## Alternatives considered

- **A memory that a model fills and searches by itself**, as other apps have: it costs a request per conversation, keeps text nobody approved, and what a session read on a web page could reach every later session. The reviewed rule stays the only thing that lasts.
- **Moving the rules once and deleting the app's list**: simpler, but it loses rules when the host refuses them, and an app that also talks to older hosts still needs the list.
- **Merging by time instead of version**: the clocks of two devices differ.

## Consequences

- An older app keeps attaching its own rules. The daemon takes one that both have only once, by its ID or its text, and follows the newer version, also when that one is switched off.
- An older daemon ignores all this, and the app behaves with it as before.
- Everybody who may manage workspaces on a computer can write rules for its projects that also reach the sessions of others there, with the author's name.
- Sessions carried over from another computer get the rules of the new one; a rewound session and a side chat keep those they had.
- A host keeps at most 200 rules of 4000 characters each.

## Verification

`TestRulesMoveToTheHost`, `TestSettledRulesLeaveTheBook`, `TestRulesOfTheHostAndTheApp` and `TestRuleAuthorIsNamedToOthers` cover the exchange and the author in the app, the tests of `stored_rules_test.go` in the packages `session` and `server` and `rules_test.go` in `store` what sessions get, permissions and versions, `rule_cmds_test.go` the command, and `TestKajiRuleProposal` the way from an old rule and a proposal in the app to a session that another client starts.
