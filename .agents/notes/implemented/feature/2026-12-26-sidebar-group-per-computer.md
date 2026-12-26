# Agent Note: A group for each computer in the sidebar

Status: implemented

## Problem

The sidebar listed the workspaces of all other computers in one list under "Other hosts", each with a badge that named its computer. A computer without workspaces did not show at all, and starting a workspace on another computer meant switching to it first.

## Decision

- Each saved computer besides the active one is a group: its name with the number of its workspaces, which folds them, then the workspaces. While they are folded, the name also shows the most urgent of what they wait on. The badge moved from every row to the name of the group.
- With more than two other computers the groups start folded, so they do not push each other and the active computer's workspaces out of view. One that the user folded or opened stays that way.
- A computer in reach shows without workspaces too, in one line. While the list is filtered, only computers with a match show.
- The + beside a name switches to that computer and opens the New workspace dialog once it is connected; on a phone it opens the page that starts a session. It is off while the computer is out of reach.
- The active computer has no group of its own: its workspaces are the list above, grouped as the user chose, and the header's + is for it.

## Alternatives considered

- A creation dialog that works on a computer without switching to it: projects, branches, providers and rules in the dialog all come from the active connection.

## Consequences

- `kaji.sidebarCollapsed` holds `host:<id>` for a computer the user folded and `host-open:<id>` for one they opened, as the default depends on how many there are.
- Drafts, open files and the New workspace dialog are kept per computer or start empty, as with every switch: text typed for the computer the user leaves is there again on the way back.
- Computers linked only through the active daemon are not listed, as before: the app has no saved entry to switch to.

## Verification

- The scenarios `TestKajiHostGroups` and `TestKajiHostGroupsPhone`: groups by name, folding by the user and by the number of computers, + on a computer with and without workspaces, and a draft that waits on the computer it was written for.
