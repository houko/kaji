# Agent Note: Decisions are kept as notes in the repository

Status: implemented

## Problem

Most changes to Kaji are written by agents in sessions that end with the pull request. The code keeps what was decided; what was rejected, and why, stays in a pull request body or a closed session. The next person or agent who changes the same module sees only the result, and can bring back an approach that was already tried and given up. `docs/` does not fill the gap: its pages explain to users and operators how something works now.

## Decision

Decisions live under `.agents/notes`, one file per decision, with the status as the first directory: `proposed`, `implemented`, `rejected` or `archived`. An implemented note follows the code. When its decision no longer holds, the note is archived with a content hash and can no longer change.

The method is the skill `.agents/skills/write-notes-like-deepseek`, taken over from nsgo-dev/nsgo-game. `.claude/skills` holds a symbolic link to it, because Claude Code looks for project skills there and other agents look in `.agents/skills`. The rule that says when a change needs a note is in `CLAUDE.md`.

The checks are TypeScript files without packages, which Node 22.18 or later runs as they are. `make verify-notes` runs all three. The `Lint workflows` job in `.github/workflows/ci.yml` runs the same command, and that workflow starts only by hand.

Changing an archived note breaks its seal in `.agents/notes/archived/manifest.json`. `make verify-notes` also compares the seals with the ones at the commit where the branch left `origin/main`, so rewriting a seal along with its note is found too. The script compares with `HEAD` by default, which finds nothing once the rewritten seal is committed.

## Alternatives considered

- **A check on every pull request**: it would stop a broken note, or a change to an archived one, before it lands, and it takes seconds. Pull requests were deliberately reduced to a check for conflicts in #417, so the check stays in the workflow that is started by hand and authors run `make verify-notes` themselves.
- **Taking over the notes of nsgo-game as well**: they are good examples of the format, and some are about NSGo, which Kaji uses too. They decide things about a game engine, though, and a search here would return decisions that do not bind Kaji.
- **Design pages under `docs/design`**: the directory exists and needs no tooling. A page there has no status, so a reader cannot tell a rejected idea from a current one, and nothing keeps a superseded page from being edited.

## Consequences

- One search, `rg --hidden <keyword> .agents/notes`, finds current, planned and rejected decisions, and the path of each hit says which it is.
- A non-trivial pull request takes longer to write. Decisions made before this note are not filled in after the fact; a note appears when a change touches one.
- Nothing blocks a pull request that breaks a note or leaves one out. If broken notes reach main repeatedly, the first alternative should be looked at again.
- Working on notes needs Node 22.18 or later, or Bun with `NOTES_RUNNER=bun`. Building and testing Kaji's Go modules does not.

## Verification

`make verify-notes` passes on this tree. It fails when a required section is removed from a note, when an archived note is changed, and when its seal is rewritten to match the change.
