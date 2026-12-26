# Agent Note: A card with the details of a sidebar row

Status: implemented

## Problem

A row of the workspace list has room for one line. A longer title is cut, and the model, the branch and what the session said last are seen only after the workspace is opened, which also marks it as read.

## Decision

- A card beside the row opens while the pointer rests on it (`detailsCard`, over NSGo's `ui.HoverCard`). It shows the whole title and comment, what goes on and since when, the agent and its model, the branch, and the last reply or, before there is one, the last prompt.
- The session is the one the row itself stands for (`rowSessionID`).
- Nothing on the card can be pressed. The row's buttons and menu do that.
- No card for the workspace on screen, whose window shows all of it, nor while the row is dragged or its menu is open.
- It opens for the pointer only. The keyboard goes through many rows on its way.
- Only on a desktop, in the wide sidebar: a touch screen has nothing that rests, and a press must open the workspace.

## Alternatives considered

- The tooltip every shortened text could have: it repeats the title alone.
- Two or three lines per row: the list would show half as many workspaces.

## Consequences

- Resting on a row does not mark it as read.
- The card is built only when it opens, so the list costs two views more per row and no more subscriptions to the sessions.

## Verification

- The scenario `TestKajiSidebarDetails` rests on a row with a long title, opens the row's menu and the workspace, and checks where the card stands.
