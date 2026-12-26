---
name: kaji-advisor
description: Spin up a single Kaji session as an advisor for a second opinion on the current task. Use when the user says "advisor", "second opinion", "what does X think", or wants an outside take without delegating the work itself.
user-invocable: true
argument-hint: "[--profile <name>] <question or topic>"
---

# Kaji Advisor

One session reads the situation and gives a judgment. You decide what to do; the advisor does not drive the work.

Use the user's request and the current conversation as input. Optional syntax: `[--profile <name>] <question or topic>`.

## Asking

Call `ask_advisor` with the question and end your turn. The advisor already gets your conversation, and its advice arrives as a message.

- Without `advisors` it asks the `Advisor` profile, which runs Claude. When the user named a profile, a model or a provider, pass the matching profile from `list_profiles`: `GPT Advisor`, `Gemini Advisor`, or one of the user's own.
- To compare opinions, name several: `advisors: ["Advisor", "GPT Advisor", "Gemini Advisor"]`. They answer independently and one message brings every answer. Do this when the user asks for it, or when a decision is costly to undo and you see good reasons on both sides.
- Ask follow-up questions with `ask_advisor` too. Archive an advisor with `archive_session` when the topic changes and fresh eyes would serve better.

## Comparing answers

Judge the reasons, not the number of votes. Say where the advisors agree, check what they disagree on against the code yourself, and put an objection of one to another with a follow-up question if the code does not settle it. Then give the user each advisor's verdict in a line, your decision and why.

The rest of this skill is for running another skill in the advisor, or for when `ask_advisor` is not in your tools.

## Prerequisites

Read the **kaji** skill. Call `list_profiles` before choosing the advisor.

## Picking the advisor

1. The user named a profile (`--profile Reviewer`): use it.
2. Otherwise choose the profile whose description fits the question: design and approach, audit and review, or research and root-cause analysis.
3. Contrast helps. When several profiles fit, prefer a different provider family from your own so the second opinion is genuinely fresh.

## The briefing

The advisor has zero context. Make it self-contained:

- The question, sharply.
- What you have considered and what you have ruled out.
- Relevant files by path (do not paste them; let the session read).
- An explicit ask: "give me a recommendation, with reasoning."

End with the no-edits suffix:

```
This is analysis only. Do NOT edit, create, or delete any files. Do NOT write code.
```

## Forwarded skills

If the request references another skill (`/review`, `/skill:review`, or `$review`), tell the advisor to run it:

```
Invoke the `<name>` skill against this task. Load it before doing anything else.
```

Pass the remaining arguments through as that skill's input.

## Launch and synthesize

Call `create_session` with the briefing and the chosen `profile`, then end your turn. The response arrives as a message; without `gather_sessions` in your tools you are no Kaji session and get none, so call `wait_for_session` until it is there. Read it and give the user the advisor's verdict plus your recommendation.

## Persistent advisor

If the user wants ongoing input, keep the session and use `send_session_message` for follow-ups; each answer arrives as a message too. Stop using it when the topic shifts and fresh context would serve better.
