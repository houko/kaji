# Agent Note: A mark for work that is not merged

Status: implemented

## Problem

The workspace list showed the lines that are not committed, and nothing for commits that never reached the base branch. A finished session whose branch was forgotten looked the same as one whose work was merged. The daemon could tell them apart, but only cleanup asked.

## Decision

- **The daemon counts, with the checkout** (`CheckoutStatus.Unmerged`): commits of the branch that neither its base nor the default branch has. Git's proof that a squash or rebase merge took their changes makes it 0, and so does a merged pull request whose head is the current commit, before anything is fetched.
- **No git call per row and refresh.** The app reads the number from the status it has already. The daemon reads a checkout when something in it changed, resolves the branches from git's files, and runs `rev-list` and `merge-tree` only after one of them moved.
- **The default branch counts beside the base**, since a branch stacked on another keeps that base after the lower one is merged and deleted.
- **A change on disk is now compared with the workspace's own base** too. The watcher used the default branch, while the list and the header used the base, so the two could disagree about one workspace.
- **The mark is one faint glyph** before the line counts, with the sentence in its tooltip and in the details card. Changes that are not committed get no second mark, the line counts say it. The base branch itself has none: what it has not pushed is a different question, which the header answers.

## Alternatives considered

- **Asking for the state of all workspaces every few seconds**, as a separate request: the checkout status is pushed when something changed and already carries the rest of what the row shows.
- **A label or a color of the row**: both belong to the user, and an unmerged branch is the normal state of work in progress.

## Consequences

- A merge made on the forge without a pull request that Kaji can read shows once the base branch was fetched.
- A git before 2.38 cannot prove a squash merge, so its commits stay marked.
