# Agent Note: A lost agent session starts over with the chat history

Status: implemented

## Problem

A session resumes the conversation its agent keeps in files of its own. Those files disappear: Claude Code deletes transcripts after a month, a user clears the folder, a home directory moves. What followed depended on the agent, and none of it was right. Codex and Muse failed every further turn. Claude Code answered with an error result that read as a finished turn, so nothing was said and the next message met the same dead session. ACP agents, Pi and Kaji's own agent started an empty session, so the agent had forgotten everything while the chat above still showed it.

## Decision

A provider that finds the conversation gone ends the turn with `SessionLostError` (`packages/daemon/providers/session_lost.go`). `runProviderTurn` then drops the dead session and sends the same prompt again to a new one, behind the chat history Kaji builds for provider switches, within the same token budget. The timeline shows the existing "Started a fresh session with the chat history" row with the reason below it.

- **Once, at once, and whatever `turn_retries` says**, because the second try has nothing to resume and cannot fail in the same way.
- **Only a try that did nothing is repeated.** If the error comes later, the turn fails, but the session is dropped all the same, so the next prompt starts over instead of failing again.
- **Compacting a lost session starts over too.** The history is as short as a compaction would have made the context, so it counts as one, and a prompt waiting behind the compaction still runs.
- **Each provider decides what "gone" means from what its CLI answers.** Codex, Claude Code, Pi and Muse are matched by their message or kind. ACP agents word it freely (Gemini CLI says only "Internal error"), so any answered error counts, except a missing login and a failure that passes: those keep the session, where they used to throw it away.
- **Pi is asked about its file first**, since it starts an empty session at a missing path without a word. A custom launch command may run Pi elsewhere, so there the check is left out.

## Alternatives considered

- **Tell the user to start a new session**: Muse did. The person would have to carry over the history that Kaji has.
- **Recreate the agent's own transcript from the timeline**: it would keep tool results whole, but each agent has a private format that changes between versions.
- **A retry in each provider**: they do not know the timeline.

## Consequences

- The new session knows the conversation as text within the handoff budget; earlier tool results are shortened, and what the agent had cached is paid for again.
- ACP agents that offer no way to reopen a session still start an empty one each turn, as before.
- A turn that went on across a daemon restart is not repeated; the next prompt starts over.

## Verification

`TestLostSessionIsTold` holds the answers recorded from the installed CLIs of Claude Code, Codex, Gemini CLI, Qwen Code, OpenCode, Kimi and Pi for a session they do not have; Muse is matched by its documented error kind. `TestLostSessionGoesOnWithTheHistory`, `TestSessionLostBetweenTwoTries`, `TestSessionLostMidTurnStartsOverWithTheNextPrompt` and `TestCompactingALostSessionStartsOver` cover the session, `TestLostSessionGoesOnInTheWorker` a real worker, and `TestKajiLostSession` the row in the app.
