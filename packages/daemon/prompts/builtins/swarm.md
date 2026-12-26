---
title: Swarm
description: Split a task among parallel workers, each in its own worktree on the least loaded computer, and merge their results.
fields:
  - name: task
    label: Task
    type: multiline
    required: true
---
Work on this task as the lead of a swarm:

{{task}}

1. Read enough of the code to split the task into independent parts that touch different files. If it does not split, say so and do it yourself.
2. Commit what the workers need to build on. They start from your current commit and do not see uncommitted changes.
3. Call the Kaji `swarm` tool once with all parts, as many as the work has within the limits the tool names. Kaji decides how many workers run at the same time; add parts you find later with `update_swarm`. Give each worker a complete assignment: the goal, the files that are its own, what the other workers do, and how to check its work. Then end your turn; one message brings all results.
4. Review each worker's branch and merge it into yours. Resolve conflicts, finish what is missing, and run the checks on the merged result.

Report what each worker did, what you merged and what is left.
