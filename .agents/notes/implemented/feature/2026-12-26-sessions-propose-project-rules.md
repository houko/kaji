# Agent Note: A session proposes a rule for its project

Status: implemented

## Problem

A session often finds out something about a project that no file says: a command that has to run first, a convention, a trap. The next session finds it out again. Task rules already carry such knowledge into new sessions, but only the user could write one, and has to notice the moment for it.

## Decision

- **A session offers a rule with `propose_project_rule`**, a rule and one sentence on why. The proposal is part of the session's snapshot, so it survives a restart and reaches every client.
- **Nothing applies until the user adopts it.** A rule ends up in the instructions of every later session, and what a session read on a web page or in a tool's output must not get there by itself. The card opens the review dialog that rules from a reply already use, where the text, the reason and the scope can be changed first. Later keeps it among the suggestions in Settings.
- **An adopted proposal is an ordinary task rule** of the project, or of the host for work without a project. There is no second store of notes with its own rules on what applies where, and it can be switched off in Settings like any other.
- **The card waits until the session rests** and comes after everything that blocks work, one rule at a time.
- **The number is bounded**: at most three wait at a time, each short enough to read on the card, and a session cannot offer one it already works under. Known secrets of the workspace are masked.
- **What the user decided about is remembered with the project**, whether it was adopted or declined, so no session of the project offers it again, also after a restart. Wordings that differ only in case and spacing are the same rule.

## Alternatives considered

- **Extracting notes from every finished conversation with a model**: it costs a request per session and yields many notes that nobody asked for. A tool leaves the choice to the session that knows what cost it time.
- **Applying notes at once, with a list to clean up later**: less work for the user, but a planted instruction would reach later sessions unseen.
- **Writing to `CLAUDE.md` or `AGENTS.md`**: every provider reads those, but it changes the user's repository, and a session can already do that when asked.

## Consequences

- Rules lived with the client at first, so a rule adopted on one computer applied to sessions started from there only. Since `2026-12-26-the-host-keeps-rules.md` the host keeps them.
- The tool's description is part of what each session with the Kaji tools reads.
- A declined rule in other words is a new one. Telling sessions what was declined would prevent that, but it would carry text nobody adopted into their instructions.
- The phone app does not show proposals yet; they wait for the desktop app.

## Verification

`TestProposeProjectRuleTool` covers what is accepted and refused, `TestDeclinedRuleStaysDeclined` that a decision outlasts a restart, `TestRuleProposalReachesClientsAndIsResolved` the request that settles a proposal, `TestRuleProposalWaitsForTheSessionToRest` and `TestAdoptedRuleProposalReachesLaterSessions` the card and the rules of later sessions, and `TestKajiRuleProposal` the way from the card to the list in Settings.
