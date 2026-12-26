# Agent Note: Issues become board cards

Status: implemented

## Problem

The PR tab lists the open issues of the repository, Linear and Jira, and starts a workspace from one at once. A user who wants to plan first had to copy an issue's title, text and address into a card by hand, and nothing said that an issue was on a board already.

## Decision

Each row of the issue list, on the desktop and on the phone, has "Add to Board" beside "Start Worktree". The card keeps which issue it stands for (`BoardCard.Issue`: provider, key or number, address), shows it as `#12` and opens it. A row whose issue has a card says "On the Board" and leads there.

- **The daemon makes the card** (`BoardCardUpsertRequest.Issue`), so the app, `kaji board add --issue` and the `create_board_card` tool give the same one. The prompt is the project's issue prompt filled with the issue, which is what a workspace started from the issue is asked. It is on the card, so the user can read and change it before it runs.
- **One issue, one card for the whole project**: adding it again, to another board or from another device, returns the card there is, in whatever column. Two cards would mean two sessions on one issue. The address decides whether it is the same issue, as numbers repeat between repositories.
- **Nothing is written to the forge**: no comment, label or state.

## Alternatives considered

- **Keep a board in step with a repository's issues, as alma does**: it closes issues, needs a label filter and a list of what to skip, and fills a board with work nobody chose. The user adds the issues that matter.
- **GitHub Projects**: another model of columns with write access, for few users.
- **Render the prompt when the card starts**: the text would be fresh, but the user could neither see nor change it on the card.
- **Refuse the second add**: a script would have to read an error to find the card it wants.

## Consequences

- A card is a copy: a later change of the issue is not in it. The link leads to the current text.
- An issue longer than a card's prompt may be is cut, with a line that says where the rest is.
- The list of issues does not show its cards on a daemon from before this change, and the button is hidden there.
- Deleting a card leaves the issue free to be added again.

## Verification

`packages/daemon/boards` tests one card per issue across boards, columns and requests at the same time, edits that keep the issue, and a long issue. `TestIssueCardUsesRepoIssuePrompt` covers the repository's prompt, `TestBoardCardFromIssueCLI` the command and that the forge is only read, and `TestKajiIssueCards` the list, the board and the phone.
