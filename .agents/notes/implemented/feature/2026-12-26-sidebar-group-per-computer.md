# Agent Note: A group for each computer in the sidebar

Status: implemented

## Problem

The sidebar listed the workspaces of all other computers in one list under "Other hosts", each with a badge that named its computer. A computer without workspaces did not show at all, and starting a workspace on another computer meant switching to it first.

## Decision

- Each saved computer besides the active one is a group: its name with the number of its workspaces, which folds them, then the workspaces. The badge moved from every row to the name of the group.
- A computer in reach shows without workspaces too. While the list is filtered, only computers with a match show.
- The + beside a name switches to that computer and opens the New workspace dialog once it is connected; on a phone it opens the page that starts a session. It is off while the computer is out of reach.
- The active computer has no group of its own: its workspaces are the list above, grouped as the user chose, and the header's + is for it.

## Alternatives considered

- A creation dialog that works on a computer without switching to it: projects, branches, providers and rules in the dialog all come from the active connection.

## Consequences

- Folded computers are remembered like folded projects, under `host:<id>` in `kaji.sidebarCollapsed`.
- Computers linked only through the active daemon are not listed, as before: the app has no saved entry to switch to.

## Verification

- The scenarios `TestKajiHostGroups` and `TestKajiHostGroupsPhone`: groups by name, folding, and + on a computer with and without workspaces.
