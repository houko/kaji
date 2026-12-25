---
name: kaji-handoff
description: Hand off the current task to another Kaji session with full context. Use when the user says "handoff", "hand off", "hand this to", or wants to pass work to another session or agent.
user-invocable: true
---

# Kaji Handoff

Transfer the current task (context, decisions, failed attempts, constraints) to a fresh session. The receiving session starts with zero context, so the handoff prompt must be a self-contained briefing.

Use the user's request and the current conversation as input, including any arguments supplied with the skill invocation.

## Prerequisites

Read the **kaji** skill. Call `list_profiles` before choosing the receiving session. Do not create it until you have read the configured profiles and their descriptions.

## Parsing arguments

1. **Session profile**: an explicit profile name first; otherwise the profile whose description best matches the work. If no profile fits, pick an installed provider (`kaji provider ls`).
2. **Isolation**: "in a worktree" or "worktree" means create a worktree first (`kaji worktree create --branch <short-branch>`), using a short branch name derived from the task, and give its path as the session's `cwd`.
3. **Task description**: anything else the user said.

## The handoff prompt

```
## Task
[Imperative description.]

## Context
[Why this task exists, required context.]

## Relevant files
- `path/to/file` - [what it is and why it matters]

## Current state
[What's done, what works, what doesn't.]

## What was tried
- [Approach] - [why it failed or was abandoned]

## Decisions
- [Decision - rationale]

## Acceptance criteria
- [ ] [Criterion]

## Constraints
- [Must-not / must-preserve]
```

Preserve task semantics. Investigate-only means "DO NOT edit files." Fix means "implement the fix." Refactor means "refactor, not rewrite." Carry the user's exact intent.

## Launch

1. Choose the working directory: the current workspace, or the worktree created above.
2. Call `create_session` with the briefing as `prompt`, the chosen `cwd`, and the profile's name as `profile` (or the `provider` and `model` when no profile fits).
3. Return the session ID and its directory to the user.

Do not wait or poll for the session to finish.
