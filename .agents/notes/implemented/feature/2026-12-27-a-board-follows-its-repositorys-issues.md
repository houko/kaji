# Agent Note: A board follows its repository's issues

Status: implemented

## Problem

"Issues become board cards" copies the issues a user picks, once. A board for a repository that takes its work from issues was out of date as soon as somebody opened, closed or reopened one, and a card that was done left its issue open. A GitHub project covers this for teams that plan in one; most repositories have none, and GitLab and Gitea have no such project.

## Decision

A board can follow the issues of its project's repository (`Board.Issues`), all of them or those with a label. It is off until the user turns it on for the board, in the board's settings or with `kaji board issues on`.

- **Following only reads.** Open issues become To do cards, the oldest first. A card goes to done when its issue is closed. When the issue is reopened, the card comes back to To do, or to the review when a session worked on it, where Send back goes on.
- **Changing the repository is a second switch** (`Write`), off by default as well, since everybody who sees the repository sees it. With it, moving a card to done closes its issue and a card's menu opens one. The card says "Closes #12 when done" for as long as that is so, and asks before it opens an issue. Only the user's own move counts: a card that a project or its issue moved to done closes nothing, and neither does one that was done before the switch was on. Nothing is commented, as a session's last words are not for the public.
- **A reopened issue stays open.** The card remembers the state its issue had at the last sync, and only an issue known to be open gets a request to close it, right after it was read once more. The time of the request is saved before it is sent. When the answer never came, as after a restart, and the issue is open, nobody can tell a lost request from an issue that was closed and reopened, so Kaji leaves it open and says so on the card.
- **An issue is opened once.** The card is marked before the request, and the issue carries the ID of the card in a comment that is not shown. After a lost answer both the next sync and the next try look for that comment first, and a try that cannot look opens nothing.
- **What an outsider wrote waits for the user**, as in a board with a project. GitHub says who the author is to the repository. GitLab and Gitea do not, so there only the issues of a private repository may start by themselves.
- **One question per sync.** After the first reading the board asks what changed since the last one, on the forge's clock, so a quiet repository costs one request every three minutes. It asks the list, not the search, which knows an issue only a while after it was opened.

## Alternatives considered

- **Keep title and text in step**: a prompt would change after the user read it, and an outsider could change what auto-run starts. The card links to the issue.
- **Webhooks**: they need an address the forge reaches.
- **Reopen the issue of a card that leaves done**: the user did not ask for it, and it notifies everybody again.
- **One switch for both**: following would then be a decision about publishing.

## Consequences

- The first reading takes at most 200 open issues, the newest, and the board says when there are more. A later one takes 500 changes and goes on from there.
- A deleted card stays deleted: the board remembers its issue (at most 500).
- When the board stops following, the cards stay and forget the state of their issues.
- An issue that is deleted or moved to another repository leaves its card as it is.

## Verification

`packages/daemon/boards` covers what comes in, closing, reopening before and after the card moved, refusals, lost answers, a daemon that stops in the middle of closing and of opening, and a board that stops following, against a repository in memory. `packages/daemon/git` covers the requests to and answers of `gh`, `glab` and `tea`. `TestBoardIssuesCLI` runs the command and `TestKajiBoardIssues` the app on the desktop and the phone, both with a stand-in for `gh`. No real issue was opened or closed.
