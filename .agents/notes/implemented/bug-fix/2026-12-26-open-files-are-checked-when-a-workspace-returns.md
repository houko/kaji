# Agent Note: Open files are checked when a workspace returns

Status: implemented

## Problem

The app ends the subscriptions of a workspace's open files when the user leaves it, and brought the tabs back later as they were. If an agent had changed a file meanwhile, the tab showed the old text without a sign, and the user could go on editing it.

## Decision

- **Coming back to a workspace treats its tabs like a reconnect**: `restoreWorkspaceSession` calls `resubscribeOpenFiles`. The answer to a subscription carries the version on disk, so a tab without edits reloads, and one with unsaved edits shows the banner that is already there for a file that changed or is gone. Without a connection nothing happens, and the next connect does the same.
- **A tab keeps the first subscription that arrives.** When the user leaves and comes back quickly, the answer for the visit before can still land. The later one is ended again at once, so the daemon does not watch a file twice.
- **An answer counts only for the workspace it was asked for.** Before, one for the workspace just left could replace the subscription of a tab of the same name in the next one, which then got no more changes.
- **An image that is loaded is not loaded again** with a new subscription. A changed one reloads through its version.

## Alternatives considered

- **Keep the subscriptions of workspaces that are not shown**: the tabs would be right at once. The daemon would watch the files of every workspace visited, and their updates would have to reach tabs that are put away.

## Consequences

- For the moment the answer takes, the tab still shows the old text. What is typed in it is kept, with the banner.

## Verification

`TestReturningToAWorkspaceShowsItsFilesAsTheyAre` and `TestSwitchingBackAtOnceKeepsOneWatch` in `apps/kaji/internal/state/workspace_surface_test.go`.
