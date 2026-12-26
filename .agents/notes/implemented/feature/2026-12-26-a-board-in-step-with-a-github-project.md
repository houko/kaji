# Agent Note: A board in step with a GitHub project

Status: implemented

## Problem

A team that plans in a GitHub project had its work twice: once there, and once more on Kaji's board, where cards start sessions. "Issues become board cards" copies one issue at a time and never says on GitHub that somebody works on it, so the project was out of date as soon as a session began.

## Decision

A board can be put in step with one GitHub project, in the board's settings or with `kaji board project set`. Its columns are the options of the project's Status field.

- **Planned items become cards**: issues and drafts whose status is one of the board's columns and that are not done. The backlog, finished work and pull requests stay out, so a board does not fill with work nobody planned.
- **The later move counts.** Each card keeps where it and its item last agreed (`BoardCard.Item`). Whichever is elsewhere now has moved, and when both have, the later one wins. A card that is matched with an item for the first time follows the item, unless a session works on it already.
- **What an outsider wrote does not start by itself.** Anybody can open an issue in a public repository, and its text becomes a prompt. A card whose issue is not by an owner, member or collaborator gets `ByHand`, which auto-run skips. A card that the user made of such an issue is the user's own choice and keeps running. An item that leaves the columns, or the project, leaves its card with `ByHand` too.
- **The user puts cards into the project one by one**, from the card's menu or with `kaji board project add`: an issue on that GitHub as it is, anything else as a draft. A sync never adds a card there, since a board also holds notes that are nobody else's business.
- **A deleted card stays deleted**: the board remembers its item (at most 500) and the item stays in the project.
- **The daemon syncs** every three minutes and three seconds after a card moved, through `gh` with the account that is signed in on its host. A plain `gh auth login` may not use projects, so the error says `gh auth refresh -s project`. The last error shows on the board until a sync works again.

## Alternatives considered

- **A webhook**: it needs an address that GitHub reaches, which a computer at home does not have, and a permission for the whole organization.
- **One direction only**: from GitHub it leaves the project out of date, which is the complaint; towards GitHub it leaves the plan to be typed twice.
- **Let the project always win**: a session that finishes would be moved back to in progress by the next sync.
- **Close the issue when its card is done**: accepting a card is not the merge of its pull request. GitHub's own workflows move and close items on a merge, and the next sync takes that over.
- **Projects of Gitea, Linear and Jira**: each has its own model of columns, and Gitea has no interface for them. The board keeps the kind of link in one place, so another can follow.

## Consequences

- Only the column is kept in step. The title and text of a card are a copy from when it was made, so that a prompt the user edited, or read before it started, does not change under it.
- A project is read whole, up to 500 items that are not archived. Beyond that the rest gets no card, and a missing item does not count as gone.
- A project without an option for the review has those cards in progress. Options with other names are named with `--todo`, `--in-progress`, `--review` and `--done`; the app has no field for them.
- Cards that somebody works on without a session (in progress in the project, never started here) do not take one of auto-run's places.

## Verification

`packages/daemon/boards` covers what comes in, who wins, a move during a sync, items outside the columns, deleted cards, issues that have a card already, outsiders, adding a card and errors, against a project in memory. `packages/daemon/git` covers the requests and answers of `gh`, `TestBoardProjectCLI` the command with a stand-in for `gh`, and `TestKajiBoardProject` the app on the desktop and the phone. The fields of the requests were checked against GitHub's published schema; no real project was changed.
