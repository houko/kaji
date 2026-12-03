---
title: Restack commits
description: Rewrite the branch's commits into a clean series with an identical final tree.
---
Rewrite the commits on `{{branch}}` since `{{merge_base}}` into a clean series of logical commits with conventional commit messages.

- First note the current HEAD with `git rev-parse HEAD`.
- Keep the final tree byte-identical: when you are done, `git diff <the noted HEAD>` must print nothing. Check it.
- Do not push.

Report the old and new commit lists when you are done.
