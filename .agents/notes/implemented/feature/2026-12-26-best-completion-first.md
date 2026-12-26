# Agent Note: Best completion first

Status: implemented

## Problem

The lists after `@`, `/`, `$` and `#` in the message box took the first rows that contain the query, in the order of their source, up to a cap of 5 to 14. In a large project `@main` listed twelve files in a folder called `main` and never `main.go`, and `/review` stood below every command with the word inside its name.

## Decision

- Every row is graded: the same name, a name that starts with the query, a word in it that does, the query inside the name, and the query elsewhere, as in a file's folders. The best grades come first, and equal ones keep the order of their source.
- A file's name counts with and without its extension. An issue counts by its number first.
- The kinds of a list stay apart and keep their caps, so nothing that was listed for a kind is crowded out by another kind.
- The search ends early only when the cap is full of exact matches. It reads the names once and keeps at most the cap for each grade.

## Alternatives considered

- Fuzzy matching of letters that are apart: it finds more with less typing, but it fills the list with rows the user cannot explain, and the query is usually part of a name.

## Consequences

- The first row changes as the query grows, so Return takes the best match and not the one that stood first in the project.
- A list of short names, such as the skills, keeps its order until something is typed.

## Verification

- `TestCompletionsPutTheBestMatchFirst` and `TestCompletions` in `internal/ui/workspace`, and `BenchmarkComposerCompletions5000Files`.
