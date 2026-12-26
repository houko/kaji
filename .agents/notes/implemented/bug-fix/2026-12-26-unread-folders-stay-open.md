# Agent Note: A folder that cannot be read stays open

Status: implemented

## Problem

Any failure to read a folder closed it in the file tree without a word: a request that ran out of time, a connection that broke, a folder without permission. After a short break of the connection the expanded tree had collapsed.

## Decision

The folder stays open with the entries it had, and a line under it says that it could not be read. Pressing the line reads it again, and the reason shows on hover. The folders that failed are read again once the host is back.

- **A deleted folder** goes when the listing of the folder above it no longer has it. Until then its own failure proves nothing. Retrying therefore reads the folder above it too.
- **Merged folders**: one row can stand for `a/b/c`, and each of these is listed on its own, so a folder also counts as present while a row leads through it.
- **While the host is away** only folders that have nothing to show carry the line. The window already says that the host is away, and a tree with ten open folders would say it ten more times.

## Alternatives considered

- **An error code for a missing folder**: older daemons would not send it, and the listing above already tells.

## Consequences

- An entry deleted while its folder cannot be read stays visible until the folder can be read again.

## Verification

`TestExplorerKeepsUnreadFoldersOpen` goes through retrying, reconnecting and deleting. `TestMissingFrom` and `TestBuildTreeRowsSaysWhatIsUnread` cover merged folders and the root.
