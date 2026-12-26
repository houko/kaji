---
name: kaji-committee
description: Form a committee of two high-reasoning Kaji sessions to step back, do root cause analysis, and produce a plan. Use when stuck, looping, tunnel-visioning, or facing a hard planning problem.
user-invocable: true
---

# Kaji Committee

Two sessions from contrasting profiles, fresh context, planning a solution in parallel.

Use the user's request and the current conversation as input.

## Prerequisites

Read the **kaji** skill. Call `list_profiles` before choosing members. Contrast is the point of a committee, so pick profiles from different provider families when possible.

## Composition

- one member whose profile fits planning, research, or root-cause analysis
- one contrasting high-reasoning member from another provider family

If the user names profiles, use those. If fewer than two suitable profiles exist, pick installed providers from `kaji provider ls` and tell the user.

## Hard rules

- No edits. Every prompt to a member ends with:

  ```
  This is analysis only. Do NOT edit, create, or delete any files. Do NOT write code.
  ```

- Do not hurry members. Models can reason for 15 to 30 minutes. End your turn and let the message with their answers wake you; do not send hurry-ups or stop them.

## Workflow

1. Write one problem-level prompt.
2. Call `create_session` twice with the same prompt and a different `profile` each.
3. Call `gather_sessions` with both session IDs and end your turn. One message brings both responses. Without that tool you are no Kaji session and nothing wakes you: call `wait_for_session` for each member, and again when it times out.
4. Resolve disagreements by passing each member's argument to the other with `send_session_message`, then gather them and end your turn again.
5. Repeat until they converge.

Share the consensus with the user, and summarize where the members diverged and how they resolved it.
