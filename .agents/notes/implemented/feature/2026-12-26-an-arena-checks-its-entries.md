# Agent Note: An arena checks its entries and remembers whose work was kept

Status: implemented

## Problem

An arena gives several agents the same prompt and leaves the comparison to the reader: branches and line counts next to each other. The first question, whether the result works at all, took opening each worktree and running the tests by hand. And what the comparison taught was gone with the next one, though choosing whom to enter is the decision an arena could inform best.

## Decision

- **An arena can have a check**, a command such as the project's tests. It runs in each entry's folder when its session finishes a turn, and the entry shows whether it passed and the end of what a failed one printed. It can be run again, from the entry or with `kaji arena check`.
- **A new turn outdates the check.** A run that is going is ended and its outcome is cleared, so a green mark never belongs to older work. A run that the end of the daemon cut short starts over.
- **The check informs and does not decide.** An entry that fails can be kept, since the test may be what is wrong.
- **Two checks at a time**, because entries finish close together and a test run may use the whole computer. Each has 15 minutes.
- **A check needs the permission of a terminal** (`workspace.write`), on top of the one to launch an arena, because it runs a command on the computer.
- **Adopting an entry records who took part and whose work was kept**, with the outcome of the checks, but no prompt. `kaji arena standings` counts the last 500 arenas per agent and model, for one project if wanted, and the launcher shows it next to each entry. An arena of one says nothing and does not count.

## Alternatives considered

- **Ranking by a model that reads the changes**: it costs a request for each entry and is an opinion, while a check is a fact the reader chose.
- **Adopting the first entry that passes**: a passing test says that the work is not broken, not that it is the better one.
- **Points or levels per agent**: with few arenas they look exact and are not. "Kept 4 of 7" says how much it rests on.

## Consequences

- An older daemon would drop the check without a word, so the app does not offer it there and the command refuses.
- Only arenas that are decided by adopting an entry count. One that is archived without a choice does not.

## Verification

`TestArenaStandings` covers the count, `arena_check_test.go` in the package `server` the runs, a turn during a run, a rerun of the launch and the record, `TestArenaCLI` the commands and `TestKajiOrcaFeaturesVisualAcceptance` the launcher and the entries.
