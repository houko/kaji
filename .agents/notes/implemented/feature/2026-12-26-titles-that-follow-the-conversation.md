# Agent Note: Titles that follow the conversation

Status: implemented

## Problem

A session gets its title from its first prompt and the first reply. Someone who goes on in the same session with other work finds it later under a title that says nothing about most of it, and has to regenerate the title by hand.

## Decision

- **A switch beside the other metadata settings, off by default.** A title that changes by itself is harder to find again for someone who remembers the old one, and each look is a request to the metadata model, so it is the user's choice.
- **Every four completed turns the daemon asks whether the title still fits**, with the title and the end of the conversation, cut the way a recap is. The model returns the title itself when it does, and the prompt tells it to prefer that: a new step of the same work is no reason.
- **Only titles Kaji owns.** One the user gave stays, a rename while the question is out wins, side chats keep the title cut from their question, and a session whose provider names it itself is left to the provider.
- **Turns are counted from when the title was last written or looked at**, also while the switch is off, so switching it on in a long session has an effect with its next turn.

## Alternatives considered

- **After every turn**: the title would be right sooner, for four times the requests, and would change more often.
- **Always on**: see above.
- **The first exchange plus the last prompt**, as the first title is made: it cannot tell a short aside from other work.

## Consequences

- The end of the conversation goes to the metadata model, which can be another provider than the session's, as it does for a recap.
- The count and whether the provider names the session are kept in memory, so after a restart of the daemon the next look comes after four turns again.
- The title of the workspace does not follow.

## Verification

`TestTitleFollowsTheConversation` covers when the title is looked at, that it stays when it fits, and that titles of the user and of the provider are left alone. `TestTitleProvenanceAndRegenerate` runs it through a daemon with the switch on, `TestFollowTitlePrompt` covers the request, and `TestKajiSessionRecap` the switch.
